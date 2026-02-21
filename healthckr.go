// Package healthckr provides Kubernetes-compatible health check endpoints for Go microservices.
//
// This package implements the three standard Kubernetes health probe types:
//   - Liveness probes: Determine if the application is running
//   - Readiness probes: Determine if the application can handle traffic
//   - Startup probes: Determine if the application has started successfully
//
// Basic usage:
//
//	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
//	defer stop()
//
//	service := healthckr.New(
//	    healthckr.WithAddr(":8081"),
//	    healthckr.WithReadyProbe(func() error {
//	        // Check database connection, etc.
//	        return nil
//	    }),
//	)
//
//	// Start the health check server in background
//	go func() {
//	    if err := service.Start(ctx); err != nil {
//	        // Fail fast: Kubernetes will kill the pod anyway if health checks are configured, better to exit immediately
//	        log.Fatalf("Health check server error: %v", err)
//	    }
//	}()
//
//	// Do your application initialization here...
//
//	// Signal when your application is ready for traffic
//	service.StartupComplete()
//
//	// Wait for shutdown
//	<-ctx.Done()
package healthckr

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Preallocated response byte slices to avoid allocations on each request.
var (
	liveResponse       = []byte("LIVE")
	readyResponse      = []byte("READY")
	notReadyResponse   = []byte("NOT READY")
	startedResponse    = []byte("STARTED")
	notStartedResponse = []byte("NOT STARTED")
)

// Service provides Kubernetes-compatible health check endpoints for microservices.
// It implements liveness, readiness, and startup probes as separate HTTP endpoints.
//
// The Service is safe for concurrent use after New() returns. Readiness probes can be
// added dynamically at any time using AddReadyProbe(), even after the server has started.
//
// Health check endpoints:
//   - /health/live: Liveness probe (always returns 200 OK if server is running)
//   - /health/ready: Readiness probe (returns 200 OK only if all ready probes pass)
//   - /health/startup: Startup probe (returns 200 OK after StartupComplete() is called)
type Service struct {
	started         atomic.Bool
	readyProbes     []func() error
	probesMu        sync.RWMutex
	httpServer      *http.Server
	shutdownTimeout time.Duration
	setupOnce       sync.Once
	probeTimeout    time.Duration // Timeout for individual probe execution
	maxProbes       int           // Maximum number of readiness probes
}

// Option is a function type for configuring the Service.
type Option func(*Service)

// WithAddr sets the address for the health check server.
func WithAddr(addr string) Option {
	return func(s *Service) {
		if s.httpServer != nil {
			s.httpServer.Addr = addr
		}
	}
}

// WithServer allows you to provide a custom HTTP server instance to allow custom address and settings.
func WithServer(srv *http.Server) Option {
	return func(s *Service) {
		if srv != nil {
			s.httpServer = srv
		}
	}
}

// WithReadyProbe allows you to add custom readiness probes.
func WithReadyProbe(probe func() error) Option {
	return func(s *Service) {
		if probe != nil { // Don't allow nil probes
			s.probesMu.Lock()
			defer s.probesMu.Unlock()
			s.readyProbes = append(s.readyProbes, probe)
		}
	}
}

// WithShutdownTimeout sets the maximum time to wait for graceful shutdown.
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(s *Service) {
		s.shutdownTimeout = timeout
	}
}

// WithProbeTimeout sets the timeout for individual probe execution.
// Default: 5 seconds.
func WithProbeTimeout(timeout time.Duration) Option {
	return func(s *Service) {
		if timeout > 0 {
			s.probeTimeout = timeout
		}
	}
}

// WithMaxProbes sets the maximum number of readiness probes allowed.
// This prevents unbounded memory growth and excessive health check times.
// Default: 25 probes.
func WithMaxProbes(max int) Option {
	return func(s *Service) {
		if max > 0 {
			s.maxProbes = max
		}
	}
}

// New creates a new health check service with the given options.
// By default, the service listens on :8081 and has no readiness probes.
//
// Default HTTP server timeouts follow security best practices:
//   - ReadHeaderTimeout: 5s (protects against Slowloris attacks)
//   - ReadTimeout: 10s (limits total request time)
//   - WriteTimeout: 10s (limits response time)
//   - IdleTimeout: 120s (keeps alive connections timeout)
//   - MaxHeaderBytes: 1MB (limits header size)
//
// Example:
//
//	service := healthckr.New(
//	    healthckr.WithAddr(":8081"),
//	    healthckr.WithReadyProbe(checkDatabase),
//	)
//
// New creates a new health check service with the given options.
// By default, the service listens on :8081 and has no readiness probes.
//
// Default HTTP server timeouts follow security best practices:
//   - ReadHeaderTimeout: 5s (protects against Slowloris attacks)
//   - ReadTimeout: 10s (limits total request time)
//   - WriteTimeout: 10s (limits response time)
//   - IdleTimeout: 120s (keeps alive connections timeout)
//   - MaxHeaderBytes: 1MB (limits header size)
//
// Default probe settings:
//   - ProbeTimeout: 5s (timeout for each individual probe)
//   - MaxProbes: 25 (maximum number of readiness probes to prevent unbounded growth)
//
// Example:
//
//	service := healthckr.New(
//	    healthckr.WithAddr(":8081"),
//	    healthckr.WithReadyProbe(checkDatabase),
//	)
func New(opts ...Option) *Service {
	// Create service with defaults
	service := &Service{
		httpServer: &http.Server{
			Addr: ":8081",
			// ReadHeaderTimeout protects against Slowloris attacks by limiting time to read headers
			ReadHeaderTimeout: 5 * time.Second,
			// ReadTimeout limits the time for reading the entire request including body
			ReadTimeout: 10 * time.Second,
			// WriteTimeout limits the time for writing the response
			WriteTimeout: 10 * time.Second,
			// IdleTimeout limits the time for keep-alive connections
			IdleTimeout: 120 * time.Second,
			// MaxHeaderBytes limits the size of request headers (1MB default is fine)
			MaxHeaderBytes: 1 << 20, // 1 MB
		},
		readyProbes:     make([]func() error, 0),
		shutdownTimeout: 3 * time.Second,
		probeTimeout:    5 * time.Second,
		maxProbes:       25,
	}

	// Apply options
	for _, opt := range opts {
		opt(service)
	}

	return service
}

// AddReadyProbe adds a new readiness probe to the service.
// This method is thread-safe and can be called at any time, even after the server has started.
// The probe will be executed on the next readiness check.
//
// Note: The service has a maximum limit of 25 probes (configurable with WithMaxProbes).
// Additional probes beyond the limit are silently ignored to prevent:
//   - Unbounded memory growth from unlimited probe additions
//   - Health check timeouts from excessive probe execution time
//   - Kubernetes probe failures due to slow responses
func (s *Service) AddReadyProbe(probe func() error) {
	if probe == nil { // Don't allow nil probes
		return
	}
	s.probesMu.Lock()
	defer s.probesMu.Unlock()
	// Limit to prevent unbounded growth and excessive check times
	if len(s.readyProbes) >= s.maxProbes {
		return
	}
	s.readyProbes = append(s.readyProbes, probe)
}

// IsReady returns true if the service has started and all readiness probes pass.
// This method is thread-safe and can be called concurrently.
// It acquires a read lock to copy the probe slice, then releases the lock before
// executing probes to allow concurrent additions.
func (s *Service) IsReady() bool {
	if !s.started.Load() {
		return false
	}

	// Copy probes under lock, then release before execution to minimize contention
	s.probesMu.RLock()
	probes := make([]func() error, len(s.readyProbes))
	copy(probes, s.readyProbes)
	s.probesMu.RUnlock()

	// Execute probes with timeout to prevent hanging
	ctx, cancel := context.WithTimeout(context.Background(), s.probeTimeout)
	defer cancel()

	for _, probe := range probes {
		done := make(chan error, 1)
		go func(p func() error) { done <- p() }(probe)

		select {
		case err := <-done:
			if err != nil {
				return false
			}
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// StartupComplete marks the service as having completed its startup process.
// After calling this, the /health/startup endpoint will return 200 OK.
// This should be called once your application has finished initializing.
func (s *Service) StartupComplete() {
	s.started.Store(true)
}

// setupHandlers configures the health check endpoints.
// This method is safe to call multiple times; handlers are only set up once.
func (s *Service) setupHandlers() {
	s.setupOnce.Do(func() {
		healthMux := http.NewServeMux()
		healthMux.HandleFunc("/health/live", s.handleLiveness)
		healthMux.HandleFunc("/health/ready", s.handleReadiness)
		healthMux.HandleFunc("/health/startup", s.handleStartup)
		s.httpServer.Handler = healthMux
	})
}

// StartAsync starts the health check server in a goroutine and returns immediately.
// Returns an error channel that will receive any startup errors.
//
// Note: The caller is responsible for shutting down the server by calling
// Shutdown() when the service needs to stop. The returned error channel
// only receives startup errors; http.ErrServerClosed is not considered an error.
func (s *Service) StartAsync() <-chan error {
	errChan := make(chan error, 1)
	s.setupHandlers()

	go func() {
		defer close(errChan)
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	return errChan
}

// Start starts the health check server and blocks until the context is cancelled.
// Handles graceful shutdown when context is done.
func (s *Service) Start(ctx context.Context) error {
	s.setupHandlers()

	errChan := make(chan error, 1)
	go func() {
		defer close(errChan)
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	// Give server a brief moment to fail on startup errors (e.g., port in use)
	// This prevents race condition between startup errors and context cancellation
	time.Sleep(10 * time.Millisecond)

	select {
	case err := <-errChan:
		return fmt.Errorf("health check server startup failed: %w", err)
	case <-ctx.Done():
		if err := s.Shutdown(); err != nil {
			return fmt.Errorf("health check server shutdown failed: %w", err)
		}
		return nil
	}
}

// Shutdown gracefully shuts down the health check server.
// It waits up to ShutdownTimeout (default 3 seconds, configurable with WithShutdownTimeout)
// for active connections to close before forcing shutdown.
// Returns any error encountered during shutdown.
func (s *Service) Shutdown() error {
	s.started.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	if err := s.httpServer.Shutdown(ctx); err != nil {
		return fmt.Errorf("graceful shutdown failed: %w", err)
	}
	return nil
}

// handleStartup responds with the startup status of the service
// This check indicates whether the service has completed its startup process and ready to handle requests.
func (s *Service) handleStartup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if s.started.Load() {
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(startedResponse); err != nil {
			log.Printf("WARN: health check write failed: %v", err)
		}
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	if _, err := w.Write(notStartedResponse); err != nil {
		log.Printf("WARN: health check write failed: %v", err)
	}
}

// handleLiveness responds with the liveness status of the service
// This is a lightweight check to see if the service is responding to be able to quickly restart it if needed.
func (s *Service) handleLiveness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(liveResponse); err != nil {
		log.Printf("WARN: health check write failed: %v", err)
	}
}

// handleReadiness responds with the readiness status of the service
// This check determines if the service is ready to handle requests or should be taken out of rotation.
func (s *Service) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Check readiness state and respond accordingly
	if s.IsReady() {
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(readyResponse); err != nil {
			log.Printf("WARN: health check write failed: %v", err)
		}
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	if _, err := w.Write(notReadyResponse); err != nil {
		log.Printf("WARN: health check write failed: %v", err)
	}
}
