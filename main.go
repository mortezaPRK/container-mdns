package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/docker/docker/client"
	"github.com/hashicorp/mdns"
)

// realMDNSPublisher is the real implementation of MDNSPublisher
type realMDNSPublisher struct{}

func (p *realMDNSPublisher) Start(ip net.IP, hostnames []string) (*MultiHostZone, func() error, error) {
	zone := newMultiHostZone(ip, hostnames)

	server, err := mdns.NewServer(&mdns.Config{Zone: zone})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to start mDNS server: %w", err)
	}

	return zone, server.Shutdown, nil
}

// realHostnameResolver is the real implementation of HostnameResolver
type realHostnameResolver struct{}

func (r *realHostnameResolver) Hostname() (string, error) {
	return osHostname()
}

// resolvePublishIP determines the IP address to publish based on precedence:
// 1. IP flag value (if non-empty)
// 2. HOSTNAME_IP environment variable
// 3. System hostname (via resolver)
func resolvePublishIP(ipFlag string, resolver HostnameResolver) (string, error) {
	if ipFlag != "" {
		return ipFlag, nil
	}

	if ip := os.Getenv("HOSTNAME_IP"); ip != "" {
		return ip, nil
	}

	hostname, err := resolver.Hostname()
	if err != nil {
		return "", fmt.Errorf("failed to get hostname: %w", err)
	}

	return hostname, nil
}

// configureLogging sets up the default slog logger with the given level and format.
func configureLogging(level, format string) {
	var logLevel slog.Level
	if err := logLevel.UnmarshalText([]byte(level)); err != nil {
		logLevel = slog.LevelInfo
	}

	opts := &slog.HandlerOptions{Level: logLevel}

	var handler slog.Handler
	if format == "json" {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	} else {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}

	slog.SetDefault(slog.New(handler))
}

// createDockerClient creates a new Docker client with API version negotiation.
// It discovers the Docker daemon via client.FromEnv (DOCKER_HOST, DOCKER_TLS_VERIFY,
// DOCKER_CERT_PATH, DOCKER_API_VERSION).
func createDockerClient() (*client.Client, error) {
	slog.Debug("creating Docker client via FromEnv")
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}
	slog.Debug("Docker client created successfully")
	return cli, nil
}

// setupSignalHandling configures signal handling for graceful shutdown.
// Returns a context that will be cancelled when SIGINT/SIGTERM is received.
func setupSignalHandling() context.Context {
	ctx, cancel := context.WithCancel(context.Background())

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigs
		slog.Info("received signal, shutting down...")
		cancel()
	}()

	return ctx
}

// runApp is the main application logic, extracted for testability
func runApp(ctx context.Context, cli DockerClient, publisher MDNSPublisher, hostnameResolver HostnameResolver, interval time.Duration, ipFlag string) error {
	publishIP, err := resolvePublishIP(ipFlag, hostnameResolver)
	if err != nil {
		return fmt.Errorf("failed to resolve publish IP: %w", err)
	}

	slog.Debug("resolved publish IP", "ip", publishIP)

	initialHostnames, err := getHostnames(ctx, cli)
	if err != nil {
		return fmt.Errorf("failed to get hostnames: %w", err)
	}

	slog.Info("starting mDNS publisher", "hostnames", len(initialHostnames))

	zone, shutdown, err := publisher.Start(net.ParseIP(publishIP), initialHostnames)
	if err != nil {
		return fmt.Errorf("failed to start mDNS publisher: %w", err)
	}
	defer func() {
		if err := shutdown(); err != nil {
			slog.Error("failed to shutdown mDNS publisher", "error", err)
		}
	}()

	if err := dockerEventProducer(
		ctx,
		cli,
		interval,
		func() error {
			hostnames, err := getHostnames(ctx, cli)
			if err != nil {
				return fmt.Errorf("error getting hostnames: %w", err)
			}

			zone.Sync(hostnames)

			return nil
		},
	); err != nil {
		return fmt.Errorf("docker event producer failed: %w", err)
	}

	return nil
}

func main() {
	var (
		interval  = flag.Duration("interval", 5*time.Second, "Burst gate interval to avoid excessive updates during rapid Docker events")
		ip        = flag.String("ip", "", "IP address to publish (overrides HOSTNAME_IP env)")
		logLevel  = flag.String("log-level", "info", "Log level: debug, info, warn, error")
		logFormat = flag.String("log-format", "text", "Log format: text, json")
	)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: %s [flags]\n\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Flags:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, `
Docker Connection Discovery:
  This tool discovers the Docker daemon via environment variables (client.FromEnv):
    DOCKER_HOST        - Daemon socket to connect to (default: unix:///var/run/docker.sock)
    DOCKER_TLS_VERIFY  - Enable TLS verification
    DOCKER_CERT_PATH   - Directory containing TLS certificates
    DOCKER_API_VERSION - Set a specific API version (overrides API version negotiation)
    DOCKER_CONFIG      - Directory containing Docker config files
`)
	}

	flag.Parse()

	configureLogging(*logLevel, *logFormat)

	ctx := setupSignalHandling()

	cli, err := createDockerClient()
	if err != nil {
		slog.Error("failed to create Docker client", "error", err)
		os.Exit(1)
	}

	publisher := &realMDNSPublisher{}
	hostnameResolver := &realHostnameResolver{}

	if err := runApp(ctx, cli, publisher, hostnameResolver, *interval, *ip); err != nil {
		slog.Error("application error", "error", err)
		os.Exit(1)
	}
}
