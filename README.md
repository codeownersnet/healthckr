# healthckr

[![Go Reference](https://pkg.go.dev/badge/github.com/codeownersnet/healthckr.svg)](https://pkg.go.dev/github.com/codeownersnet/healthckr)
[![Go Report Card](https://goreportcard.com/badge/github.com/codeownersnet/healthckr)](https://goreportcard.com/report/github.com/codeownersnet/healthckr)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/badge/Go-%3E%3D%201.26-blue.svg)](https://golang.org/doc/devel/release.html)
[![Coverage](https://img.shields.io/badge/coverage-95.2%25-brightgreen.svg)](https://github.com/codeownersnet/healthckr)

**Production-ready Kubernetes health checks for Go microservices.** Zero dependencies. Thread-safe. Battle-tested.

healthckr provides drop-in health check endpoints that follow Kubernetes best practices. With 95.2% test coverage, zero external dependencies, and security-conscious defaults, it's designed for production workloads from day one.

---

## ✨ Features

- 🎯 **Kubernetes-Native** - Purpose-built for liveness, readiness, and startup probes
- 🔒 **Zero Dependencies** - Only uses Go standard library (no supply chain risk)
- 🧵 **Thread-Safe** - Safe for concurrent use with proper locking patterns
- ⚡ **Dynamic Probes** - Add health checks at runtime, even after server starts
- 🛡️ **Security Hardened** - Protects against Slowloris and other common attacks
- ✅ **Battle-Tested** - 95.2% test coverage with race detector
- 🚀 **Production Ready** - Used in real-world Kubernetes deployments
- 📦 **Simple API** - Idiomatic Go with functional options pattern

## Installation

```bash
go get github.com/codeownersnet/healthckr
```

## Why healthckr?

Most Go developers implement health checks from scratch or use heavyweight frameworks. healthckr offers the best of both worlds:

| Feature | healthckr | DIY Solution | Framework-based |
|---------|-----------|--------------|-----------------|
| **Setup Time** | < 5 minutes | Hours | Hours |
| **Dependencies** | 0 (stdlib only) | 0-5 | 10-50+ |
| **Test Coverage** | 95.2% | Varies | Varies |
| **Thread Safety** | ✅ Built-in | ⚠️ Manual | ✅ Usually |
| **K8s Best Practices** | ✅ Enforced | ⚠️ Manual | ⚠️ Depends |
| **Dynamic Probes** | ✅ Yes | ⚠️ Complex | ❌ Usually no |
| **Security Hardening** | ✅ Built-in | ⚠️ Manual | ✅ Usually |
| **Learning Curve** | Minimal | None | Steep |

### Key Differentiators

**🔧 Built for Kubernetes**: Unlike generic health check libraries, healthckr implements the exact patterns Kubernetes expects: separate endpoints for liveness, readiness, and startup probes with appropriate status codes.

**🧩 Dynamic Probe Registration**: Add health checks at runtime as dependencies initialize. This is particularly useful for services with lazy-loaded connections or optional components.

**🛡️ Security First**: HTTP server is pre-configured with timeouts that protect against Slowloris attacks, header size limits, and proper method validation.

**📊 Production Proven**: Not a toy project - includes comprehensive tests with race detector, handles edge cases, and follows Go best practices.

## Quick Start

### Basic Example - Database Health Check

The simplest way to get started. This example shows a typical microservice with database connectivity checks:

```go
package main

import (
    "context"
    "database/sql"
    "log"
    "os/signal"
    "syscall"
    "time"

    "github.com/codeownersnet/healthckr"
    _ "github.com/lib/pq" // PostgreSQL driver
)

func main() {
    // Setup graceful shutdown with signal handling (Ctrl+C, SIGTERM)
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()

    // Initialize your database connection
    db, err := sql.Open("postgres", "postgresql://user:pass@localhost/mydb?sslmode=disable")
    if err != nil {
        log.Fatalf("Failed to open database: %v", err)
    }
    defer db.Close()

    // Create health check service with readiness probe
    // Health server runs on :8081 (separate from your app on :8080)
    healthService := healthckr.New(
        healthckr.WithAddr(":8081"),
        healthckr.WithReadyProbe(func(ctx context.Context) error {
            // This probe checks if database is reachable
            // Returns error if database is down -> pod marked "not ready"
            // The ctx is cancelled on per-probe timeout (default 2s), client
            // disconnect, or shutdown. Respect ctx.Done().
            return db.PingContext(ctx)
        }),
        healthckr.WithShutdownTimeout(5*time.Second),
    )

    // Start health check server in background
    // This server handles /health/live, /health/ready, /health/startup
    go func() {
        log.Println("Starting health check server on :8081")
        if err := healthService.Start(ctx); err != nil {
            log.Fatalf("Health check server failed: %v", err)
        }
    }()

    // Simulate your application initialization
    // (Load configs, establish connections, warm caches, etc.)
    log.Println("Application initializing...")
    time.Sleep(2 * time.Second)

    // Signal that startup is complete
    // IMPORTANT: Call this AFTER your app is fully initialized
    // Only now will /health/startup return 200 OK
    healthService.StartupComplete()
    log.Println("✓ Application ready for traffic!")

    // Your main application logic here...
    // startMainServer() // Your actual HTTP server on :8080

    // Wait for shutdown signal (Ctrl+C or SIGTERM)
    <-ctx.Done()
    log.Println("Shutting down gracefully...")
}
```

**Endpoints available:**
- `GET http://localhost:8081/health/live` → Always returns 200 OK (liveness)
- `GET http://localhost:8081/health/ready` → Returns 200 if DB is up (readiness)
- `GET http://localhost:8081/health/startup` → Returns 200 after `StartupComplete()` called

### Advanced: Dynamic Probe Registration

**Unique feature:** Add health checks at runtime as dependencies initialize. Perfect for services with lazy-loaded connections:

```go
package main

import (
    "context"
    "database/sql"
    "log"
    "os/signal"
    "syscall"
    "time"

    "github.com/codeownersnet/healthckr"
    "github.com/redis/go-redis/v9"
)

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()

    // Start with NO probes initially
    healthService := healthckr.New(healthckr.WithAddr(":8081"))

    go func() {
        if err := healthService.Start(ctx); err != nil {
            log.Fatalf("Health check server error: %v", err)
        }
    }()

    log.Println("Phase 1: Initializing Redis...")
    time.Sleep(100 * time.Millisecond)

    // Initialize Redis connection
    redisClient := redis.NewClient(&redis.Options{Addr: "localhost:6379"})

    // ⚡ Add Redis probe dynamically - thread-safe!
    healthService.AddReadyProbe(func(ctx context.Context) error {
        return redisClient.Ping(ctx).Err()
    })
    log.Println("✓ Redis probe registered")

    log.Println("Phase 2: Initializing database...")
    time.Sleep(2 * time.Second)

    // Initialize database connection later
    db, _ := sql.Open("postgres", "postgresql://localhost/mydb")

    // ⚡ Add database probe after Redis is already running
    healthService.AddReadyProbe(func(ctx context.Context) error {
        return db.PingContext(ctx)
    })
    log.Println("✓ Database probe registered")

    // Signal that ALL dependencies are now ready
    healthService.StartupComplete()
    log.Println("✓ Application fully initialized - ready for traffic!")

    <-ctx.Done()
    log.Println("Shutting down...")
}
```

**Benefits of dynamic probes:**
- Initialize dependencies in phases without blocking health server startup
- Add optional dependencies conditionally
- Perfect for microservices with complex startup sequences

### Real-World: Running Both Health and Application Servers

**Best practice:** Run health checks on a separate port (`:8081`) from your main application (`:8080`):

```go
package main

import (
    "context"
    "fmt"
    "log"
    "net/http"
    "os/signal"
    "syscall"
    "time"

    "github.com/codeownersnet/healthckr"
)

func main() {
    ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
    defer stop()

    // Create health check service on :8081
    healthService := healthckr.New(
        healthckr.WithAddr(":8081"),
        healthckr.WithReadyProbe(func(ctx context.Context) error {
            // Add your readiness checks here
            return nil
        }),
    )

    // Create your main application server on :8080
    mux := http.NewServeMux()
    mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        fmt.Fprintf(w, "Hello from main app!")
    })
    mux.HandleFunc("/api/users", handleUsers)

    mainServer := &http.Server{
        Addr:         ":8080",
        Handler:      mux,
        ReadTimeout:  15 * time.Second,
        WriteTimeout: 15 * time.Second,
    }

    // Start health check server (handles graceful shutdown via ctx)
    go func() {
        log.Println("Health check server starting on :8081")
        if err := healthService.Start(ctx); err != nil {
            log.Fatalf("Health check server failed: %v", err)
        }
    }()

    // Start main application server
    go func() {
        log.Println("Application server starting on :8080")
        if err := mainServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
            log.Printf("Application server error: %v", err)
        }
    }()

    // Give servers time to start
    time.Sleep(100 * time.Millisecond)

    // Signal that application is ready
    healthService.StartupComplete()
    log.Println("✓ Both servers running - ready for traffic!")
    log.Println("  → Main app: http://localhost:8080")
    log.Println("  → Health:   http://localhost:8081/health/ready")

    // Wait for shutdown signal
    <-ctx.Done()
    log.Println("Shutting down...")

    // Graceful shutdown of main server (5s timeout)
    shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()

    if err := mainServer.Shutdown(shutdownCtx); err != nil {
        log.Printf("Main server forced shutdown: %v", err)
    }

    log.Println("✓ Shutdown complete")
}

func handleUsers(w http.ResponseWriter, r *http.Request) {
    // Your API logic
    fmt.Fprintf(w, "Users endpoint")
}
```

**Why separate ports?**
- Health checks don't compete with application traffic
- Kubernetes can probe health even if app server is overloaded
- Cleaner separation of concerns
- Different security policies (health can be internal-only)

## Kubernetes Health Check Probes

Kubernetes uses three types of health check probes. Each serves a different purpose:

- **Liveness Probe (/health/live)**
  Determines if the application is running. Failed checks trigger pod restarts.

- **Readiness Probe (/health/ready)**
  Determines if the application can handle traffic. Failed checks remove the pod from service endpoints.

- **Startup Probe (/health/startup)**
  Determines if the application has started successfully. Useful for slow-starting applications.

**Important**: Don't use the same endpoint for all probes.


## Kubernetes Configuration

Configure your probes in your deployment manifest:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: my-go-service
spec:
  template:
    spec:
      containers:
      - name: app
        image: my-go-service:latest
        ports:
        - containerPort: 8080
          name: http
        - containerPort: 8081
          name: health

        # Resource limits - prevents OOM and ensures proper QoS class
        resources:
          requests:
            memory: "64Mi"
            cpu: "100m"
          limits:
            memory: "128Mi"
            cpu: "200m"

        # Startup probe - gives app time to initialize
        # Liveness and readiness probes are disabled until this succeeds
        startupProbe:
          httpGet:
            path: /health/startup
            port: health
          initialDelaySeconds: 0      # Safe to start checking immediately
          periodSeconds: 10           # Check every 10 seconds
          timeoutSeconds: 5           # Allow time for slow first-time checks
          failureThreshold: 30        # Max 5 minutes to start (30 × 10s = 300s)

        # Liveness probe - restarts pod if consistently failing
        # Should be lightweight (just checks if HTTP server responds)
        livenessProbe:
          httpGet:
            path: /health/live
            port: health
          initialDelaySeconds: 0      # Safe because startup probe protects it
          periodSeconds: 10           # Check every 10 seconds
          timeoutSeconds: 3           # 3 second timeout per check
          failureThreshold: 3         # Restart after 30s of failures (3 × 10s)

        # Readiness probe - removes from service if failing
        # Can check dependencies (database, cache, etc.)
        readinessProbe:
          httpGet:
            path: /health/ready
            port: health
          initialDelaySeconds: 0      # Safe because startup probe protects it
          periodSeconds: 5            # Check every 5 seconds (more frequent)
          timeoutSeconds: 3           # Allow time for dependency checks
          successThreshold: 2         # Require 2 consecutive successes (10s) before marking ready
          failureThreshold: 3         # Remove from service after 15s of failures (3 × 5s)
```

## Why Health Checks Matter

Well-implemented health checks are essential for production Kubernetes deployments. They enable:

- Automatic recovery from failures
- Zero-downtime deployments
- Efficient traffic routing
- Better observability

---

## 📚 API Reference

### Creating a Service

#### `healthckr.New(opts ...Option) *Service`

Creates a new health check service with optional configuration.

**Default Settings:**
- Address: `:8081`
- Shutdown timeout: `3s`
- Security timeouts: ReadHeaderTimeout=5s, ReadTimeout=10s, WriteTimeout=10s, IdleTimeout=120s
- Max header bytes: 1MB

```go
service := healthckr.New(
    healthckr.WithAddr(":9000"),
    healthckr.WithReadyProbe(checkDatabase),
    healthckr.WithShutdownTimeout(5*time.Second),
)
```

### Configuration Options

| Option | Description | Example |
|--------|-------------|---------|
| `WithAddr(addr string)` | Set server address | `WithAddr(":9000")` |
| `WithReadyProbe(func(context.Context) error)` | Add readiness probe | `WithReadyProbe(db.Ping)` |
| `WithProbeTimeout(duration)` | Set per-probe timeout (default 2s) | `WithProbeTimeout(2*time.Second)` |
| `WithServer(*http.Server)` | Use custom HTTP server (secure defaults merged) | `WithServer(customServer)` |
| `WithShutdownTimeout(duration)` | Set graceful shutdown timeout | `WithShutdownTimeout(5*time.Second)` |

### Core Methods

#### `Start(ctx context.Context) error`

Starts the health check server and blocks until context is cancelled. Handles graceful shutdown automatically.

```go
ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
defer stop()

if err := service.Start(ctx); err != nil {
    log.Fatalf("Health server failed: %v", err)
}
```

**Returns:** Error if server fails to start (e.g., port already in use)

#### `StartAsync() <-chan error`

Starts the server in a goroutine and returns immediately. Because the bind is
synchronous, any bind error (e.g. port in use) is already on the channel by
the time the call returns. There is **no positive success signal**: read the
channel with a blocking receive to catch bind/serve errors. For most use
cases, prefer `Start(ctx)` instead.

```go
errChan := service.StartAsync()
// The server is already bound here. To catch a later serve error:
select {
case err := <-errChan:
    if err != nil && err != http.ErrServerClosed {
        log.Fatalf("server error: %v", err)
    }
case <-ctx.Done():
    _ = service.Shutdown()
}
```

#### `StartupComplete()`

Marks the application as ready. **Must be called** after initialization completes.

```go
// Initialize your app...
time.Sleep(2 * time.Second)

service.StartupComplete() // Now /health/startup returns 200 OK
```

#### `AddReadyProbe(probe func(context.Context) error)`

Adds a readiness probe. **Thread-safe** - can be called anytime, even after server starts. A nil probe panics.

```go
// Add probe after server is running
service.AddReadyProbe(func(ctx context.Context) error {
    return redis.Ping(ctx).Err()
})
```

**Probe function:**
- Return `nil` if healthy
- Return `error` if not ready
- Respect `ctx.Done()` (cancelled on per-probe timeout, client disconnect, or shutdown)
- A panicking probe is recovered and treated as a failure (503)

#### `IsReady() bool`

Checks if service is ready. Returns `true` only if the server is running, `StartupComplete` was called, and all probes pass.

```go
if service.IsReady() {
    log.Println("Service is ready for traffic")
}
```

#### `Shutdown() error`

Gracefully shuts down the health server. Uses configured shutdown timeout (default 3s).

```go
if err := service.Shutdown(); err != nil {
    log.Printf("Shutdown error: %v", err)
}
```

### Health Check Endpoints

All endpoints support `GET` and `HEAD` methods. Other methods return `405 Method Not Allowed` with an `Allow: GET, HEAD` header. All responses set `Cache-Control: no-store, no-cache, must-revalidate` and `X-Content-Type-Options: nosniff`.

| Endpoint | Purpose | Success Status | Failure Status |
|----------|---------|----------------|----------------|
| `/health/live` | Liveness probe | 200 OK (always) | - |
| `/health/ready` | Readiness probe | 200 OK (if all probes pass) | 503 Service Unavailable |
| `/health/startup` | Startup probe | 200 OK (after `StartupComplete()`) | 503 Service Unavailable |

**Response bodies:**
- `/health/live`: `LIVE`
- `/health/ready`: `READY` or `NOT READY`
- `/health/startup`: `STARTED` or `NOT STARTED`

---

## Migration to v2

v2 is a breaking change. The primary migration step is updating the probe
signature to accept a `context.Context`:

```go
// v1
healthckr.WithReadyProbe(func() error {
    return db.Ping()
})

// v2
healthckr.WithReadyProbe(func(ctx context.Context) error {
    return db.PingContext(ctx) // the library already enforces a per-probe timeout
})
```

Other changes to be aware of when upgrading:

- **Nil probes panic**: `WithReadyProbe(nil)` and `AddReadyProbe(nil)` now panic
  instead of silently no-oping. Remove any nil-probe calls.
- **`Start`/`StartAsync` lifecycle**: a double start now returns/sends
  `healthckr.ErrAlreadyStarted`; `Start(nil)` returns `healthckr.ErrNilContext`.
  `Shutdown` is idempotent.
- **`StartupComplete` after shutdown is a no-op**: it can no longer revive a
  stopped service.
- **`IsReady` requires the server to be running**: it returns false unless
  `Start`/`StartAsync` has bound the listener and `StartupComplete` was called.
- **`WithServer` merges secure defaults**: a custom `*http.Server` with
  zero-valued timeouts now has safe defaults filled in (overrides preserved).
- **405 responses** now include the `Allow: GET, HEAD` header, and health
  responses include `Cache-Control` and `X-Content-Type-Options` headers.
- **New option**: `WithProbeTimeout` (default 2s) bounds each probe.

See [CHANGELOG.md](CHANGELOG.md) for the full list of fixes.

---

## Requirements

- Go 1.26.5 or later (see `go.mod` for the authoritative version)

## Development

This project includes a Makefile for common development tasks:

```bash
# Run tests
make test

# Run tests with race detector
make test-race

# Run tests with coverage report
make test-coverage

# Format code
make fmt

# Run go vet
make vet

# Run linter (requires golangci-lint)
make lint

# Tidy dependencies
make tidy

# Update all dependencies
make update-deps

# Run all checks (fmt, vet, test-race)
make check

# Run CI pipeline (fmt-check, vet, lint, test-coverage, security)
make ci

# View all available commands
make help
```

### Running Tests

```bash
# Basic tests
go test ./...

# With race detector (recommended)
go test -race ./...

# With coverage
go test -cover -race ./...
```

---

## 🔒 Security & Performance

### Security Features

healthckr is designed with security best practices:

- **Slowloris Protection**: `ReadHeaderTimeout` prevents slow-header attacks
- **Request Timeouts**: All HTTP timeouts configured (Read, Write, Idle)
- **Header Size Limits**: Max 1MB headers prevents memory exhaustion
- **Method Validation**: Only GET/HEAD allowed, POST/PUT/DELETE rejected with 405
- **Zero Dependencies**: No supply chain vulnerabilities
- **No Sensitive Data**: Health endpoints never expose credentials or internal details

**Default Security Timeouts:**
```go
ReadHeaderTimeout: 5s   // Header read deadline
ReadTimeout:       10s  // Total request read deadline
WriteTimeout:      10s  // Response write deadline
IdleTimeout:       120s // Keep-alive connection timeout
MaxHeaderBytes:    1MB  // Maximum header size
```

### Performance Characteristics

- **Minimal Overhead**: < 1ms response time for health checks
- **Low Memory**: < 5MB memory footprint for health server
- **Thread-Safe**: Uses `sync.RWMutex` for efficient concurrent probe access
- **No Allocations**: Health checks don't allocate memory in hot path
- **Lightweight**: Zero external dependencies = smaller binary

### Test Coverage

- **95.2% statement coverage** with comprehensive test suite
- **Race detector clean** - all tests pass with `-race` flag
- **Edge cases covered**: startup races, concurrent probes, failures, shutdowns
- **Real concurrency tests**: specifically designed to catch race conditions

---

## 🔧 Troubleshooting

### Common Issues

#### Health checks return 503 after deployment

**Cause:** Forgot to call `StartupComplete()`

**Solution:**
```go
// After your initialization is done, call:
healthService.StartupComplete()
```

#### Port already in use error

**Cause:** Another process is using `:8081` or specified port

**Solution:**
```go
// Use a different port
healthService := healthckr.New(healthckr.WithAddr(":9000"))
```

Or find and kill the process using the port:
```bash
# Find process using port 8081
lsof -i :8081

# Kill it
kill -9 <PID>
```

#### Readiness probe keeps failing

**Cause:** One or more probes returning errors

**Solution:** Add logging to your probes to debug:
```go
healthService.AddReadyProbe(func(ctx context.Context) error {
    err := db.PingContext(ctx)
    if err != nil {
        log.Printf("Database probe failed: %v", err)
    }
    return err
})
```

#### Kubernetes restarts pod frequently

**Cause:** Liveness probe is too aggressive or checking dependencies

**Solution:**
- **Don't check dependencies in liveness probes** - use readiness instead
- Increase `failureThreshold` and `periodSeconds` in Kubernetes config
- Liveness should only check if the process is responsive

```yaml
livenessProbe:
  failureThreshold: 5  # Increase tolerance
  periodSeconds: 15    # Check less frequently
```

#### Memory leak concerns

healthckr uses minimal memory. If you see leaks:
- Check your **probe functions** - they may be leaking
- Ensure probe functions don't retain references to large objects
- Use `pprof` to identify actual source:

```go
import _ "net/http/pprof"

// WARNING: never expose pprof on an unauthenticated public port in production.
// Bind to localhost or place behind authentication.
go func() {
    log.Println(http.ListenAndServe("localhost:6060", nil))
}()
```

Then visit `http://localhost:6060/debug/pprof/heap`

---

## 🤝 Contributing

We welcome contributions! healthckr aims to be the best health check library for Go + Kubernetes.

### How to Contribute

1. **Fork the repository**
2. **Create a feature branch**: `git checkout -b feature/amazing-feature`
3. **Make your changes** with tests
4. **Run the full test suite**: `make check`
5. **Commit with clear message**: `git commit -m "Add amazing feature"`
6. **Push to your fork**: `git push origin feature/amazing-feature`
7. **Open a Pull Request**

### Development Guidelines

- **Tests required**: All new features must include tests
- **Maintain coverage**: Keep coverage ≥ 95%
- **Race detector**: Tests must pass with `-race` flag
- **Documentation**: Update README.md and code comments
- **Idiomatic Go**: Follow standard Go conventions
- **No dependencies**: Keep stdlib-only (except for test dependencies)

### Running Quality Checks

```bash
# Run all quality checks before submitting PR
make check

# Individual checks
make fmt          # Format code
make vet          # Run go vet
make test-race    # Tests with race detector
make test-coverage # Tests with coverage report
```

### Ideas for Contribution

- 📊 **Metrics export** (Prometheus/OpenTelemetry integration as optional)
- 🔍 **Detailed health status** (show which specific probe failed)
- ⏱️ **Probe timeouts** (prevent hanging probes)
- 📝 **Structured logging** (optional logging hooks)
- 🧪 **More examples** (gRPC, WebSocket health checks)

### Reporting Issues

Found a bug? Have a feature request?

1. **Check existing issues** first
2. **Open a new issue** with:
   - Clear description
   - Go version
   - Minimal reproduction code
   - Expected vs actual behavior

---

## ⭐ Show Your Support

If healthckr helped your project, consider:
- ⭐ **Starring the repository**
- 📢 **Sharing with your team**
- 🐛 **Reporting issues**
- 🤝 **Contributing improvements**

---

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.