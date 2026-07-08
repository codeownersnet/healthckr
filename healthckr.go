// Package healthckr provides Kubernetes-compatible health check endpoints for
// Go microservices. v2 introduces context-aware probes, per-probe timeouts, a
// guarded lifecycle state machine, and hardened HTTP responses.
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
//	    healthckr.WithReadyProbe(func(ctx context.Context) error {
//	        // Check database connection, etc. Respect ctx.Done().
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
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// ErrAlreadyStarted is returned by Start (or sent on the StartAsync channel)
// when Start/StartAsync has already been called on this Service.
var ErrAlreadyStarted = errors.New("healthckr: Start/StartAsync already called")

// ErrNilContext is returned by Start when called with a nil context.
var ErrNilContext = errors.New("healthckr: Start requires a non-nil context")

// Probe is a readiness check function. The context is cancelled when the
// per-probe timeout (WithProbeTimeout, default 2s) elapses, when the HTTP
// client disconnects, or when the service shuts down. Probes MUST be fast and
// MUST respect ctx.Done(). A panicking probe is recovered and treated as a
// failure (HTTP 503); it does not crash the health server.
type Probe func(ctx context.Context) error

// Option configures a Service.
type Option func(*Service)

// Service provides Kubernetes-compatible health check endpoints for
// microservices. It implements liveness, readiness, and startup probes as
// separate HTTP endpoints.
//
// The Service is safe for concurrent use after New returns. Readiness probes
// can be added dynamically at any time using AddReadyProbe, even after the
// server has started and even while probes are executing: the probe slice is
// copied under a brief read lock before execution, so AddReadyProbe never
// blocks on probe execution.
//
// Health check endpoints (method-pattern routed; 405 includes "Allow: GET, HEAD"):
//   - GET/HEAD /health/live    -> 200 "LIVE"       (always, if server is up)
//   - GET/HEAD /health/ready   -> 200 "READY" | 503 "NOT READY"
//   - GET/HEAD /health/startup -> 200 "STARTED" | 503 "NOT STARTED"
//
// All responses set Cache-Control: no-store, no-cache, must-revalidate and
// X-Content-Type-Options: nosniff.
type Service struct {
	readyProbes     []Probe
	probesMu        sync.RWMutex
	shutdownCtx     context.Context
	shutdownCancel  context.CancelFunc
	httpServer      *http.Server
	shutdownTimeout time.Duration
	probeTimeout    time.Duration
	startupComplete atomic.Bool
	state           atomic.Int32
	setupOnce       sync.Once
}

// Lifecycle states (numeric order matters; comparisons use >= / !=).
const (
	stateNotStarted   int32 = 0 // before Start/StartAsync
	stateRunning      int32 = 1 // listener bound, serving
	stateShuttingDown int32 = 2 // Shutdown in progress
	stateStopped      int32 = 3 // shutdown complete (or never started)
)

// WithAddr sets the address for the health check server (default ":8081").
func WithAddr(addr string) Option {
	return func(s *Service) {
		if s.httpServer != nil {
			s.httpServer.Addr = addr
		}
	}
}

// WithServer supplies a custom *http.Server. Any zero-valued security
// timeouts/limits are filled with safe defaults (preserving your non-zero
// overrides), so a custom server can never accidentally drop Slowloris
// protection. The provided *http.Server is mutated in place for the zero-valued
// security fields. A nil srv is a no-op (the default server is retained).
func WithServer(srv *http.Server) Option {
	return func(s *Service) {
		if srv == nil {
			return
		}
		if srv.ReadHeaderTimeout == 0 {
			srv.ReadHeaderTimeout = 5 * time.Second
		}
		if srv.ReadTimeout == 0 {
			srv.ReadTimeout = 10 * time.Second
		}
		if srv.WriteTimeout == 0 {
			srv.WriteTimeout = 10 * time.Second
		}
		if srv.IdleTimeout == 0 {
			srv.IdleTimeout = 120 * time.Second
		}
		if srv.MaxHeaderBytes == 0 {
			srv.MaxHeaderBytes = 1 << 20
		}
		if srv.Addr == "" {
			srv.Addr = ":8081"
		}
		s.httpServer = srv
	}
}

// WithReadyProbe adds a readiness probe to the service. Probes execute
// serially (in registration order) with short-circuit: if any probe returns an
// error, remaining probes are skipped and the check fails. A nil probe panics
// (a missing check should never be silently ignored).
func WithReadyProbe(probe Probe) Option {
	return func(s *Service) {
		if probe == nil {
			panic("healthckr: WithReadyProbe requires a non-nil probe")
		}
		s.probesMu.Lock()
		defer s.probesMu.Unlock()
		s.readyProbes = append(s.readyProbes, probe)
	}
}

// WithShutdownTimeout sets the maximum time to wait for graceful shutdown
// (default 3s). Non-positive values are ignored. It is recommended that the
// shutdown timeout exceed the probe timeout so in-flight probes can finish
// before the shutdown deadline.
func WithShutdownTimeout(timeout time.Duration) Option {
	return func(s *Service) {
		if timeout > 0 {
			s.shutdownTimeout = timeout
		}
	}
}

// WithProbeTimeout sets the per-probe execution timeout (default 2s). Each
// probe receives a context that is cancelled when this timeout elapses.
// Non-positive values are ignored (the default is retained).
func WithProbeTimeout(timeout time.Duration) Option {
	return func(s *Service) {
		if timeout > 0 {
			s.probeTimeout = timeout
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
//   - IdleTimeout: 120s (keep-alive connections timeout)
//   - MaxHeaderBytes: 1MB (limits header size)
//
// Default per-probe timeout is 2s (configurable with WithProbeTimeout).
//
// Example:
//
//	service := healthckr.New(
//	    healthckr.WithAddr(":8081"),
//	    healthckr.WithReadyProbe(checkDatabase),
//	)
func New(opts ...Option) *Service {
	s := &Service{
		httpServer: &http.Server{
			Addr:              ":8081",
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       120 * time.Second,
			MaxHeaderBytes:    1 << 20,
		},
		readyProbes:     make([]Probe, 0),
		shutdownTimeout: 3 * time.Second,
		probeTimeout:    2 * time.Second,
	}
	s.shutdownCtx, s.shutdownCancel = context.WithCancel(context.Background())
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// AddReadyProbe adds a new readiness probe to the service. This method is
// thread-safe and can be called at any time, even after the server has started
// and even while probes are executing (adds never block probe execution). The
// probe will be executed on the next readiness check. A nil probe panics.
func (s *Service) AddReadyProbe(probe Probe) {
	if probe == nil {
		panic("healthckr: AddReadyProbe requires a non-nil probe")
	}
	s.probesMu.Lock()
	defer s.probesMu.Unlock()
	s.readyProbes = append(s.readyProbes, probe)
}

// IsReady returns true if the service is running, startup has completed, and
// all readiness probes pass. Probes execute serially with short-circuit; each
// probe is bounded by the per-probe timeout (WithProbeTimeout, default 2s) and
// is cancelled when the service shuts down. A panicking probe is recovered and
// treated as a failure. This method is safe for concurrent use.
func (s *Service) IsReady() bool {
	return s.isReady(context.Background())
}

// isReady is the shared engine. callCtx is r.Context() for the HTTP path, or
// context.Background() for the public IsReady. It is cancelled when callCtx is
// done or when the service shuts down.
func (s *Service) isReady(callCtx context.Context) bool {
	if s.state.Load() != stateRunning || !s.startupComplete.Load() {
		return false
	}

	// Copy the probe slice under a brief read lock, then release. This ensures
	// AddReadyProbe (which takes a write lock) is never blocked by probe
	// execution.
	s.probesMu.RLock()
	probes := make([]Probe, len(s.readyProbes))
	copy(probes, s.readyProbes)
	s.probesMu.RUnlock()

	// Parent cancelled by callCtx (client disconnect for the HTTP path) OR by
	// shutdownCtx (service shutdown).
	parent, parentCancel := s.probeParent(callCtx)
	defer parentCancel()

	// Serial execution with short-circuit.
	for _, p := range probes {
		pctx, pctxCancel := context.WithTimeout(parent, s.probeTimeout)
		err := s.runProbe(pctx, p)
		pctxCancel()
		if err != nil {
			return false
		}
	}
	return true
}

// probeParent returns a context cancelled when either callCtx or s.shutdownCtx
// is done.
func (s *Service) probeParent(callCtx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(callCtx)
	stop := context.AfterFunc(s.shutdownCtx, func() { cancel() })
	return ctx, func() { stop(); cancel() }
}

// runProbe executes one probe, recovering panics so a bad probe never crashes
// the health goroutine. A panic is treated as a probe failure.
func (s *Service) runProbe(ctx context.Context, p Probe) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("healthckr: readiness probe panicked: %v", r)
		}
	}()
	return p(ctx)
}

// StartupComplete marks the service as having completed its startup process.
// After calling this, the /health/startup endpoint will return 200 OK and
// readiness checks may report ready (if probes pass). This is a monotonic
// signal: once set it stays set. Calling this after shutdown has begun is a
// no-op. It is safe to call before Start.
func (s *Service) StartupComplete() {
	if s.state.Load() >= stateShuttingDown {
		return
	}
	s.startupComplete.Store(true)
}

// setupHandlers configures the health check endpoints using Go 1.22+ method
// patterns so 405 responses include the required "Allow: GET, HEAD" header.
// Safe to call multiple times; handlers are only set up once.
func (s *Service) setupHandlers() {
	s.setupOnce.Do(func() {
		mux := http.NewServeMux()
		mux.HandleFunc("GET /health/live", s.handleLiveness)
		mux.HandleFunc("HEAD /health/live", s.handleLiveness)
		mux.HandleFunc("GET /health/ready", s.handleReadiness)
		mux.HandleFunc("HEAD /health/ready", s.handleReadiness)
		mux.HandleFunc("GET /health/startup", s.handleStartup)
		mux.HandleFunc("HEAD /health/startup", s.handleStartup)
		s.httpServer.Handler = mux
	})
}

// StartAsync binds synchronously (so bind errors are available immediately),
// then serves in a goroutine, returning a buffered error channel. The channel
// receives the first bind or serve error, or is closed without error on
// graceful shutdown. Double-start yields a channel already containing
// ErrAlreadyStarted.
func (s *Service) StartAsync() <-chan error {
	errChan := make(chan error, 1)
	if !s.state.CompareAndSwap(stateNotStarted, stateRunning) {
		errChan <- ErrAlreadyStarted
		return errChan
	}
	s.setupHandlers()
	listener, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		s.state.Store(stateStopped)
		s.shutdownCancel()
		errChan <- err
		return errChan
	}
	go func() {
		if err := s.httpServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
		s.state.CompareAndSwap(stateRunning, stateStopped)
	}()
	return errChan
}

// Start starts the health check server and blocks until the context is
// cancelled (then Shutdown) or the server stops. It binds synchronously so
// bind errors (e.g. port in use) are returned immediately, with no race. A nil
// context returns ErrNilContext; a double start returns ErrAlreadyStarted.
func (s *Service) Start(ctx context.Context) error {
	if ctx == nil {
		return ErrNilContext
	}
	if !s.state.CompareAndSwap(stateNotStarted, stateRunning) {
		return ErrAlreadyStarted
	}
	s.setupHandlers()
	listener, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		s.state.Store(stateStopped)
		s.shutdownCancel()
		return err
	}
	serveErr := make(chan error, 1)
	go func() {
		err := s.httpServer.Serve(listener)
		if err != nil && err != http.ErrServerClosed {
			serveErr <- err
			s.state.CompareAndSwap(stateRunning, stateStopped)
		}
	}()
	select {
	case err := <-serveErr:
		s.state.Store(stateStopped)
		s.shutdownCancel()
		return err
	case <-ctx.Done():
		return s.Shutdown()
	}
}

// Shutdown gracefully shuts down the health check server. It is idempotent:
// only the first call performs the shutdown; concurrent or repeated calls are
// no-ops that return nil. It cancels in-flight probes (via the shutdown
// context) and waits up to ShutdownTimeout (default 3s) for active connections
// to close before forcing shutdown. Calling Shutdown on a never-started
// service is a no-op that returns nil.
func (s *Service) Shutdown() error {
	if !s.state.CompareAndSwap(stateRunning, stateShuttingDown) {
		// Already shutting down, stopped, or never started.
		s.state.Store(stateStopped)
		return nil
	}
	s.shutdownCancel()
	ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	err := s.httpServer.Shutdown(ctx)
	s.state.Store(stateStopped)
	return err
}

// writeHealthHeaders sets the standard health response headers.
func writeHealthHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-cache, must-revalidate")
	h.Set("X-Content-Type-Options", "nosniff")
}

// handleLiveness responds with the liveness status of the service. This is a
// lightweight check to see if the service is responding.
func (s *Service) handleLiveness(w http.ResponseWriter, r *http.Request) {
	writeHealthHeaders(w)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("LIVE"))
}

// handleStartup responds with the startup status of the service. This check
// indicates whether the service has completed its startup process.
func (s *Service) handleStartup(w http.ResponseWriter, r *http.Request) {
	writeHealthHeaders(w)
	if s.startupComplete.Load() {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("STARTED"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte("NOT STARTED"))
}

// handleReadiness responds with the readiness status of the service. This
// check determines if the service is ready to handle requests or should be
// taken out of rotation. The request context cancels in-flight probes if the
// client disconnects.
func (s *Service) handleReadiness(w http.ResponseWriter, r *http.Request) {
	writeHealthHeaders(w)
	if s.isReady(r.Context()) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("READY"))
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte("NOT READY"))
}
