.PHONY: lint fix clean vulncheck ci deps deps-update run help build test coverage coverage-func vet check integration-test integration-test-quick mocks

# Variables
BINARY_NAME=mdns-publisher
GO=go
GOFLAGS=-v
LINTER=golangci-lint

help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  %-25s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the binary
	@echo "Building $(BINARY_NAME)..."
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -o $(BINARY_NAME) .

test: mocks_test.go ## Run unit tests
	@echo "Running tests..."
	$(GO) test -short -timeout=5s -shuffle=on -race -coverprofile=coverage.out -covermode=atomic ./...

coverage: ## Generate HTML coverage report
	@echo "Generating coverage report..."
	$(GO) tool cover -html=coverage.out

coverage-func: ## Show coverage by function
	@echo "Coverage by function:"
	$(GO) test -coverprofile=coverage.out -covermode=atomic ./...
	$(GO) tool cover -func=coverage.out

lint: ## Run linters
	@echo "Running linters..."
	$(LINTER) run --timeout 5m ./...

fix: ## Auto-fix linting issues
	@echo "Fixing linting issues..."
	$(LINTER) run --fix --timeout 5m ./...

vet: ## Run go vet
	@echo "Running go vet..."
	$(GO) vet ./...

vulncheck: ## Check for security vulnerabilities
	@echo "Checking for vulnerabilities..."
	$(GO) run golang.org/x/vuln/cmd/govulncheck@latest ./...

check: lint vet test ## Run all checks (lint + vet + test)

ci: lint vulncheck test ## Run CI checks (lint + vulncheck + test)

deps: ## Download and tidy dependencies
	@echo "Downloading dependencies..."
	$(GO) mod download
	$(GO) mod tidy

deps-update: ## Update dependencies
	@echo "Updating dependencies..."
	$(GO) get -u ./...
	$(GO) mod tidy

integration-test: ## Run integration tests
	$(GO) test -timeout=5m -v ./...

integration-test-quick: ## Run quick integration test
	$(GO) test -timeout=5m -run TestIntegration_GetHostnamesFromRealDocker -v ./...

mocks_test.go: types.go ## Generate mocks
	$(GO) tool go.uber.org/mock/mockgen -source=types.go -destination=mocks_test.go -package=main

clean: ## Clean build artifacts
	rm -f $(BINARY_NAME)
	rm -f coverage.out coverage.html
	rm -f *.test

run: build ## Build and run the binary
	@echo "Running $(BINARY_NAME)..."
	./$(BINARY_NAME)
