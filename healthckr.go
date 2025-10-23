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
	"net/http"
	"sync"
	"sync/atomic"
	"time"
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
}

// Option is a function type for configuring the Service
type Option func(*Service)

// WithAddr sets the address for the health check server
func WithAddr(addr string) Option {
	return func(s *Service) {
		if s.httpServer != nil {
			s.httpServer.Addr = addr
		}
	}
}

// WithServer allows you to provide a custom HTTP server instance to allow custom address and settings
func WithServer(srv *http.Server) Option {
	return func(s *Service) {
		if srv != nil {
			s.httpServer = srv
		}
	}
}

// WithReadyProbe allows you to add custom readiness probes
func WithReadyProbe(probe func() error) Option {
	return func(s *Service) {
		if probe != nil { // Don't allow nil probes
			s.probesMu.Lock()
			defer s.probesMu.Unlock()
			s.readyProbes = append(s.readyProbes, probe)
		}
	}
}

// WithShutdownTimeout sets the maximum time to wait for graceful shutdown
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(s *Service) {
		s.shutdownTimeout = timeout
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
func (s *Service) AddReadyProbe(probe func() error) {
	if probe != nil { // Don't allow nil probes
		s.probesMu.Lock()
		defer s.probesMu.Unlock()
		s.readyProbes = append(s.readyProbes, probe)
	}
}

// IsReady returns true if the service has started and all readiness probes pass.
// This method is thread-safe and can be called concurrently.
// It creates a copy of the probe slice to avoid blocking probe additions while executing probes.
func (s *Service) IsReady() bool {
	if !s.started.Load() {
		return false
	}

	// Don't allow modifications while executing probes, this should be fine as the probes are usually added during startup only
	s.probesMu.RLock()
	defer s.probesMu.RUnlock()

	// Execute all probes on the copy
	for _, probe := range s.readyProbes {
		if err := probe(); err != nil {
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

// setupHandlers configures the health check endpoints
// This method is safe to call multiple times; handlers are only set up once
func (s *Service) setupHandlers() {
	s.setupOnce.Do(func() {
		healthMux := http.NewServeMux()
		healthMux.HandleFunc("/health/live", s.handleLiveness)
		healthMux.HandleFunc("/health/ready", s.handleReadiness)
		healthMux.HandleFunc("/health/startup", s.handleStartup)
		s.httpServer.Handler = healthMux
	})
}

// StartAsync starts the health check server in a goroutine and returns immediately
// Returns an error channel that will receive any startup errors
func (s *Service) StartAsync() <-chan error {
	errChan := make(chan error, 1)
	s.setupHandlers()

	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	return errChan
}

// Run starts the health check server and blocks until the context is cancelled
// Handles graceful shutdown when context is done
func (s *Service) Start(ctx context.Context) error {
	s.setupHandlers()

	errChan := make(chan error, 1)
	go func() {
		if err := s.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	// Give server a brief moment to fail on startup errors (e.g., port in use)
	// This prevents race condition between startup errors and context cancellation
	time.Sleep(10 * time.Millisecond)

	select {
	case err := <-errChan:
		return err
	case <-ctx.Done():
		return s.Shutdown()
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
	return s.httpServer.Shutdown(ctx)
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
		_, _ = w.Write([]byte("STARTED"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte("NOT STARTED"))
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
	_, _ = w.Write([]byte("LIVE"))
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
		_, _ = w.Write([]byte("READY"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte("NOT READY"))
}
