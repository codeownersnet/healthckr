# Makefile for healthckr

.PHONY: help test test-race test-coverage test-verbose fmt vet lint deps tidy build clean check-lint all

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

## vet: Run go vet
vet:
	@echo "Running go vet..."
	$(GOVET) ./...
	@echo "go vet passed"

## lint: Run golangci-lint (requires golangci-lint to be installed)
lint:
	@echo "Running golangci-lint..."
	go run github.com/golangci/golangci-lint/cmd/golangci-lint@latest run --fix ./...
	@echo "Linting passed"

secure: 
	@echo "Running gosec..."
	@go run github.com/securego/gosec/v2/cmd/gosec@latest -quiet -exclude=G101,G104,G107,G201,G202,G203,G204,G501,G601,G602,G603,G104,G304,G401,G404,G505,G601,G602,G701,G702,G703,G114 -severity medium ./...
	@echo "Security check completed"

## deps: Download dependencies
deps:
	@echo "Downloading dependencies..."
	$(GOGET) -v ./...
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

## ci: Run CI pipeline (fmt check, vet, lint, test with coverage)
ci: vet test-coverage
	@echo ""
	@echo "CI pipeline completed successfully! ✓"

## all: Run fmt, vet, and test
all: fmt vet test
	@echo ""
	@echo "Build completed successfully! ✓"
