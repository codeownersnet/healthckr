# Makefile for healthckr

.PHONY: help test test-race test-coverage test-verbose fmt fmt-check vet lint secure govulncheck deps tidy build clean update-deps verify check ci all

# Default target
.DEFAULT_GOAL := help

# Variables
GOCMD=go
GOBUILD=$(GOCMD) build
GOCLEAN=$(GOCMD) clean
GOTEST=$(GOCMD) test
GOGET=$(GOCMD) get
GOMOD=$(GOCMD) mod
GOFMT=$(GOCMD) fmt
GOVET=$(GOCMD) vet
COVERAGE_FILE=coverage.out

## help: Display this help message
help:
	@echo "healthckr - Makefile commands:"
	@echo ""
	@sed -n 's/^##//p' $(MAKEFILE_LIST) | column -t -s ':' | sed -e 's/^/ /'

## test: Run all tests
test:
	@echo "Running tests..."
	$(GOTEST) -v ./...

## test-race: Run tests with race detector
test-race:
	@echo "Running tests with race detector..."
	$(GOTEST) -race -v ./...

## test-coverage: Run tests with coverage report
test-coverage:
	@echo "Running tests with coverage..."
	$(GOTEST) -race -coverprofile=$(COVERAGE_FILE) -covermode=atomic ./...
	@echo ""
	@echo "Coverage report:"
	$(GOCMD) tool cover -func=$(COVERAGE_FILE)
	@echo ""
	@echo "To view HTML coverage report, run: go tool cover -html=$(COVERAGE_FILE)"

## test-verbose: Run tests with verbose output and race detector
test-verbose:
	@echo "Running tests with verbose output..."
	$(GOTEST) -v -race -coverprofile=$(COVERAGE_FILE) ./...

## fmt: Format Go source code
fmt:
	@echo "Formatting code..."
	$(GOFMT) ./...
	@echo "Code formatted successfully"

## fmt-check: Check formatting without modifying (CI-safe)
fmt-check:
	@echo "Checking formatting..."
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then \
		echo "Files need formatting:"; echo "$$unformatted"; exit 1; \
	fi
	@echo "Formatting OK"

## vet: Run go vet
vet:
	@echo "Running go vet..."
	$(GOVET) ./...
	@echo "go vet passed"

## lint: Run golangci-lint (uses go run; pinned version)
lint:
	@echo "Running golangci-lint..."
	@go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.10.1 run ./...
	@echo "Linting passed"

## secure: Run gosec security scanner (via golangci-lint, which includes gosec)
secure:
	@echo "Running gosec (via golangci-lint)..."
	@go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.10.1 run --enable-only gosec ./...
	@echo "Security check completed"

## govulncheck: Run govulncheck vulnerability scanner
govulncheck:
	@echo "Running govulncheck..."
	@go run golang.org/x/vuln/cmd/govulncheck@latest ./...
	@echo "Vulnerability check completed"

## deps: Download dependencies
deps:
	@echo "Downloading dependencies..."
	$(GOMOD) download
	@echo "Dependencies downloaded"

## tidy: Tidy go.mod and go.sum
tidy:
	@echo "Tidying go.mod..."
	$(GOMOD) tidy
	@echo "go.mod tidied"

## update-deps: Update all dependencies to latest versions
update-deps:
	@echo "Updating dependencies..."
	$(GOGET) go@latest
	$(GOGET) -u ./...
	$(GOMOD) tidy
	@echo "Dependencies updated"

## verify: Verify dependencies
verify:
	@echo "Verifying dependencies..."
	$(GOMOD) verify
	@echo "Dependencies verified"

## build: Build the module
build:
	@echo "Building..."
	$(GOBUILD) -v ./...
	@echo "Build completed"

## clean: Clean build artifacts and coverage files
clean:
	@echo "Cleaning..."
	$(GOCLEAN)
	rm -f $(COVERAGE_FILE)
	@echo "Cleaned"

## check: Run all checks (fmt, vet, test with race detector)
check: fmt vet test-race
	@echo ""
	@echo "All checks passed! ✓"

## ci: Run CI pipeline (fmt check, vet, lint, test with coverage, security)
ci: fmt-check vet lint test-coverage secure govulncheck
	@echo ""
	@echo "CI pipeline completed successfully! ✓"

## all: Run fmt, vet, and test
all: fmt vet test
	@echo ""
	@echo "Build completed successfully! ✓"
