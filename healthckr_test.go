package healthckr

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// --- shared helpers ---

// newService returns a Service configured to bind to an ephemeral port.
func newService(t *testing.T, opts ...Option) *Service {
	t.Helper()
	opts = append([]Option{WithAddr(":0")}, opts...)
	return New(opts...)
}

// mustStart starts the service via StartAsync (synchronous bind) and schedules
// a Shutdown cleanup. It returns the StartAsync error channel.
func mustStart(t *testing.T, s *Service) <-chan error {
	t.Helper()
	errChan := s.StartAsync()
	t.Cleanup(func() {
		_ = s.Shutdown()
		select {
		case <-errChan:
		default:
		}
	})
	return errChan
}

// serveReq dispatches a request through the service's real mux (so 405
// routing and Allow headers are exercised) and returns the recorder.
func serveReq(s *Service, method, path string) *httptest.ResponseRecorder {
	s.setupHandlers()
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(w, req)
	return w
}

// occupyAddr returns a "127.0.0.1:PORT" string and a closer that keeps the
// port occupied (for bind-failure tests).
func occupyAddr(t *testing.T) (string, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupyAddr: %v", err)
	}
	return l.Addr().String(), func() { _ = l.Close() }
}

func assertPanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic, got none")
		}
	}()
	fn()
}

func assertStatus(t *testing.T, resp *httptest.ResponseRecorder, want int) {
	t.Helper()
	if resp.Code != want {
		t.Errorf("expected status %d, got %d", want, resp.Code)
	}
}

func assertBody(t *testing.T, resp *httptest.ResponseRecorder, want string) {
	t.Helper()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != want {
		t.Errorf("expected body %q, got %q", want, string(body))
	}
}

// --- existing tests (updated to v2 signatures) ---

// TestLivenessEndpoint tests the liveness probe endpoint.
func TestLivenessEndpoint(t *testing.T) {
	service := New()
	resp := serveReq(service, http.MethodGet, "/health/live")
	assertStatus(t, resp, http.StatusOK)
	assertBody(t, resp, "LIVE")
}

// TestStartupEndpointBeforeComplete tests startup probe before StartupComplete.
func TestStartupEndpointBeforeComplete(t *testing.T) {
	service := New()
	resp := serveReq(service, http.MethodGet, "/health/startup")
	assertStatus(t, resp, http.StatusServiceUnavailable)
	assertBody(t, resp, "NOT STARTED")
}

// TestStartupEndpointAfterComplete tests startup probe after StartupComplete.
func TestStartupEndpointAfterComplete(t *testing.T) {
	service := New()
	service.StartupComplete()
	resp := serveReq(service, http.MethodGet, "/health/startup")
	assertStatus(t, resp, http.StatusOK)
	assertBody(t, resp, "STARTED")
}

// TestReadinessEndpointNotStarted tests readiness probe before startup.
func TestReadinessEndpointNotStarted(t *testing.T) {
	service := New()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusServiceUnavailable)
	assertBody(t, resp, "NOT READY")
}

// TestReadinessEndpointReady tests readiness probe when service is ready.
func TestReadinessEndpointReady(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusOK)
	assertBody(t, resp, "READY")
}

// TestReadyProbeFailure tests readiness probe when a probe fails.
func TestReadyProbeFailure(t *testing.T) {
	probeErr := errors.New("probe failed")
	service := newService(t, WithReadyProbe(func(context.Context) error { return probeErr }))
	mustStart(t, service)
	service.StartupComplete()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusServiceUnavailable)
}

// TestMultipleReadyProbes tests multiple readiness probes.
func TestMultipleReadyProbes(t *testing.T) {
	probe1Called := false
	probe2Called := false
	service := newService(t,
		WithReadyProbe(func(context.Context) error {
			probe1Called = true
			return nil
		}),
		WithReadyProbe(func(context.Context) error {
			probe2Called = true
			return nil
		}),
	)
	mustStart(t, service)
	service.StartupComplete()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusOK)
	if !probe1Called {
		t.Error("expected probe1 to be called")
	}
	if !probe2Called {
		t.Error("expected probe2 to be called")
	}
}

// TestMultipleReadyProbesOneFailure tests that one failing probe fails the check.
func TestMultipleReadyProbesOneFailure(t *testing.T) {
	service := newService(t,
		WithReadyProbe(func(context.Context) error { return nil }),
		WithReadyProbe(func(context.Context) error { return errors.New("probe failed") }),
	)
	mustStart(t, service)
	service.StartupComplete()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusServiceUnavailable)
}

// TestHTTPMethodValidationGET tests that GET is accepted on all endpoints.
func TestHTTPMethodValidationGET(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()
	for _, endpoint := range []string{"/health/live", "/health/ready", "/health/startup"} {
		resp := serveReq(service, http.MethodGet, endpoint)
		if resp.Code == http.StatusMethodNotAllowed {
			t.Errorf("GET should be allowed for %s", endpoint)
		}
	}
}

// TestHTTPMethodValidationHEAD tests that HEAD is accepted on all endpoints.
func TestHTTPMethodValidationHEAD(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()
	for _, endpoint := range []string{"/health/live", "/health/ready", "/health/startup"} {
		resp := serveReq(service, http.MethodHead, endpoint)
		if resp.Code == http.StatusMethodNotAllowed {
			t.Errorf("HEAD should be allowed for %s", endpoint)
		}
	}
}

// TestHTTPMethodValidationPOST tests that POST is rejected with 405 on all endpoints.
func TestHTTPMethodValidationPOST(t *testing.T) {
	service := New()
	for _, endpoint := range []string{"/health/live", "/health/ready", "/health/startup"} {
		resp := serveReq(service, http.MethodPost, endpoint)
		assertStatus(t, resp, http.StatusMethodNotAllowed)
	}
}

// TestStartupLifecycle tests the full startup lifecycle through the state machine.
func TestStartupLifecycle(t *testing.T) {
	service := newService(t)

	// Before startup: not running, so not ready.
	if service.IsReady() {
		t.Error("Service should not be ready before Start")
	}

	mustStart(t, service)

	// Running but startup not complete.
	if service.IsReady() {
		t.Error("Service should not be ready before StartupComplete")
	}

	// After startup complete: ready (no probes).
	service.StartupComplete()
	if !service.IsReady() {
		t.Error("Service should be ready after StartupComplete")
	}

	// After shutdown: not ready.
	_ = service.Shutdown()
	if service.IsReady() {
		t.Error("Service should not be ready after Shutdown")
	}
}

// TestConcurrentProbeAccess tests concurrent probe additions and IsReady calls (run with -race).
func TestConcurrentProbeAccess(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			service.AddReadyProbe(func(context.Context) error { return nil })
		}()
	}
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = service.IsReady()
		}()
	}
	wg.Wait()
}

// TestWithAddr tests the WithAddr option.
func TestWithAddr(t *testing.T) {
	service := New(WithAddr(":9090"))
	if service.httpServer.Addr != ":9090" {
		t.Errorf("expected addr :9090, got %s", service.httpServer.Addr)
	}
}

// TestWithShutdownTimeout tests the WithShutdownTimeout option.
func TestWithShutdownTimeout(t *testing.T) {
	timeout := 5 * time.Second
	service := New(WithShutdownTimeout(timeout))
	if service.shutdownTimeout != timeout {
		t.Errorf("expected shutdown timeout %v, got %v", timeout, service.shutdownTimeout)
	}
}

// TestWithShutdownTimeoutNonPositive tests that non-positive values are ignored.
func TestWithShutdownTimeoutNonPositive(t *testing.T) {
	service := New(WithShutdownTimeout(0))
	if service.shutdownTimeout != 3*time.Second {
		t.Errorf("expected default 3s, got %v", service.shutdownTimeout)
	}
}

// TestWithServer tests the WithServer option with custom HTTP server (overrides preserved).
func TestWithServer(t *testing.T) {
	customServer := &http.Server{
		Addr:              ":9999",
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       240 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    2 << 20,
	}
	service := New(WithServer(customServer))
	if service.httpServer != customServer {
		t.Error("expected custom server to be used")
	}
	if service.httpServer.Addr != ":9999" {
		t.Errorf("expected addr :9999, got %s", service.httpServer.Addr)
	}
	if service.httpServer.ReadTimeout != 20*time.Second {
		t.Errorf("expected ReadTimeout 20s, got %v", service.httpServer.ReadTimeout)
	}
	if service.httpServer.WriteTimeout != 20*time.Second {
		t.Errorf("expected WriteTimeout 20s, got %v", service.httpServer.WriteTimeout)
	}
	if service.httpServer.IdleTimeout != 240*time.Second {
		t.Errorf("expected IdleTimeout 240s, got %v", service.httpServer.IdleTimeout)
	}
	if service.httpServer.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("expected ReadHeaderTimeout 10s, got %v", service.httpServer.ReadHeaderTimeout)
	}
	if service.httpServer.MaxHeaderBytes != 2<<20 {
		t.Errorf("expected MaxHeaderBytes 2MB, got %d", service.httpServer.MaxHeaderBytes)
	}
}

// TestWithServerNil tests that nil server is ignored (default retained).
func TestWithServerNil(t *testing.T) {
	service := New(WithServer(nil))
	if service.httpServer == nil {
		t.Error("expected default server when nil is passed")
	}
	if service.httpServer.Addr != ":8081" {
		t.Errorf("expected default addr :8081, got %s", service.httpServer.Addr)
	}
}

// TestWithServerAndAddr tests combining WithServer and WithAddr.
func TestWithServerAndAddr(t *testing.T) {
	customServer := &http.Server{
		Addr:         ":9999",
		ReadTimeout:  20 * time.Second,
		WriteTimeout: 20 * time.Second,
	}
	service := New(WithServer(customServer), WithAddr(":7777"))
	if service.httpServer.Addr != ":7777" {
		t.Errorf("expected addr :7777, got %s", service.httpServer.Addr)
	}
	if service.httpServer.ReadTimeout != 20*time.Second {
		t.Errorf("expected ReadTimeout 20s, got %v", service.httpServer.ReadTimeout)
	}
}

// TestDefaultValues tests that default values are set correctly.
func TestDefaultValues(t *testing.T) {
	service := New()
	if service.httpServer.Addr != ":8081" {
		t.Errorf("expected default addr :8081, got %s", service.httpServer.Addr)
	}
	if service.shutdownTimeout != 3*time.Second {
		t.Errorf("expected default shutdown timeout 3s, got %v", service.shutdownTimeout)
	}
	if service.probeTimeout != 2*time.Second {
		t.Errorf("expected default probe timeout 2s, got %v", service.probeTimeout)
	}
	if service.readyProbes == nil {
		t.Error("expected readyProbes to be initialized")
	}
	if service.httpServer.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("expected ReadHeaderTimeout 5s, got %v", service.httpServer.ReadHeaderTimeout)
	}
	if service.httpServer.ReadTimeout != 10*time.Second {
		t.Errorf("expected ReadTimeout 10s, got %v", service.httpServer.ReadTimeout)
	}
	if service.httpServer.WriteTimeout != 10*time.Second {
		t.Errorf("expected WriteTimeout 10s, got %v", service.httpServer.WriteTimeout)
	}
	if service.httpServer.IdleTimeout != 120*time.Second {
		t.Errorf("expected IdleTimeout 120s, got %v", service.httpServer.IdleTimeout)
	}
	if service.httpServer.MaxHeaderBytes != 1<<20 {
		t.Errorf("expected MaxHeaderBytes 1MB, got %d", service.httpServer.MaxHeaderBytes)
	}
}

// TestStartWithContext tests the Start method with context cancellation.
func TestStartWithContext(t *testing.T) {
	service := newService(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	errChan := make(chan error, 1)
	go func() { errChan <- service.Start(ctx) }()

	select {
	case err := <-errChan:
		if err != nil && err != http.ErrServerClosed {
			t.Errorf("unexpected error from Start: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("Start did not return after context cancellation")
	}
}

// TestStartAsync tests the StartAsync method.
func TestStartAsync(t *testing.T) {
	service := newService(t)
	errChan := service.StartAsync()

	// Synchronous bind means the server is already up; just shut down.
	err := service.Shutdown()
	if err != nil && err != http.ErrServerClosed {
		t.Errorf("unexpected shutdown error: %v", err)
	}

	select {
	case err := <-errChan:
		if err != nil {
			t.Errorf("unexpected error from StartAsync: %v", err)
		}
	case <-time.After(time.Second):
		// No error, which is the expected happy path.
	}
}

// TestAddReadyProbe tests adding probes dynamically.
func TestAddReadyProbe(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()

	if !service.IsReady() {
		t.Error("service should be ready with no probes")
	}

	service.AddReadyProbe(func(context.Context) error { return nil })
	if !service.IsReady() {
		t.Error("service should be ready with passing probe")
	}

	service.AddReadyProbe(func(context.Context) error { return errors.New("probe failed") })
	if service.IsReady() {
		t.Error("service should not be ready with failing probe")
	}
}

// TestAddReadyProbeAfterStart tests adding probes after server starts.
func TestAddReadyProbeAfterStart(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()

	if !service.IsReady() {
		t.Error("service should be ready initially")
	}

	probeCalled := false
	service.AddReadyProbe(func(context.Context) error {
		probeCalled = true
		return nil
	})
	if !service.IsReady() {
		t.Error("service should be ready with new probe")
	}
	if !probeCalled {
		t.Error("new probe should have been called")
	}
}

// TestConcurrentProbeAdditionAndExecution tests concurrent probe additions and
// IsReady calls (run with -race).
func TestConcurrentProbeAdditionAndExecution(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()

	var wg sync.WaitGroup
	stop := make(chan struct{})

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				service.AddReadyProbe(func(context.Context) error {
					time.Sleep(1 * time.Millisecond)
					return nil
				})
				time.Sleep(5 * time.Millisecond)
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = service.IsReady()
				time.Sleep(2 * time.Millisecond)
			}
		}
	}()

	time.Sleep(100 * time.Millisecond)
	close(stop)
	wg.Wait()

	if !service.IsReady() {
		t.Error("service should be ready after concurrent operations")
	}
}

// --- new v2 tests ---

// TestStartBindFailurePortInUse asserts Start returns a bind error immediately
// when the port is occupied (no 10ms race), then rejects a second Start.
func TestStartBindFailurePortInUse(t *testing.T) {
	addr, release := occupyAddr(t)
	defer release()

	service := New(WithAddr(addr))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	start := time.Now()
	err := service.Start(ctx)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected bind error, got nil")
	}
	if elapsed > 500*time.Millisecond {
		t.Errorf("bind error should return immediately, took %v", elapsed)
	}
	if service.state.Load() != stateStopped {
		t.Errorf("expected state stopped, got %d", service.state.Load())
	}

	// Second Start is rejected because state is no longer notStarted.
	if err := service.Start(ctx); err != ErrAlreadyStarted {
		t.Errorf("expected ErrAlreadyStarted, got %v", err)
	}
}

// TestStartAsyncBindFailurePortInUse asserts StartAsync delivers the bind error
// on the returned channel rather than a false "success".
func TestStartAsyncBindFailurePortInUse(t *testing.T) {
	addr, release := occupyAddr(t)
	defer release()

	service := New(WithAddr(addr))
	errChan := service.StartAsync()

	select {
	case err := <-errChan:
		if err == nil {
			t.Fatal("expected bind error on channel, got nil")
		}
	case <-time.After(time.Second):
		t.Fatal("expected bind error on channel, got none")
	}
	if service.state.Load() != stateStopped {
		t.Errorf("expected state stopped, got %d", service.state.Load())
	}
}

// TestPanickingProbe asserts a panicking probe is recovered and treated as a
// failure (503) while the liveness endpoint stays 200.
func TestPanickingProbe(t *testing.T) {
	service := newService(t, WithReadyProbe(func(context.Context) error {
		panic("boom")
	}))
	mustStart(t, service)
	service.StartupComplete()

	ready := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, ready, http.StatusServiceUnavailable)

	live := serveReq(service, http.MethodGet, "/health/live")
	assertStatus(t, live, http.StatusOK)
}

// TestHangingProbeTimeout asserts a hanging probe is bounded by the per-probe
// timeout and returns 503 promptly (never hangs).
func TestHangingProbeTimeout(t *testing.T) {
	service := newService(t,
		WithProbeTimeout(100*time.Millisecond),
		WithReadyProbe(func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}),
	)
	mustStart(t, service)
	service.StartupComplete()

	start := time.Now()
	resp := serveReq(service, http.MethodGet, "/health/ready")
	elapsed := time.Since(start)
	assertStatus(t, resp, http.StatusServiceUnavailable)
	if elapsed > 1*time.Second {
		t.Errorf("probe timeout should bound the request, took %v", elapsed)
	}
}

// TestDoubleStartRejected asserts Start/StartAsync reject a second start.
func TestDoubleStartRejected(t *testing.T) {
	t.Run("Start_then_Start", func(t *testing.T) {
		service := newService(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { _ = service.Start(ctx) }()
		// Allow the first Start to bind; cancel then shutdown to settle.
		time.Sleep(20 * time.Millisecond)
		cancel()
		_ = service.Shutdown()
		if err := service.Start(ctx); err != ErrAlreadyStarted {
			t.Errorf("expected ErrAlreadyStarted, got %v", err)
		}
	})

	t.Run("StartAsync_then_Start", func(t *testing.T) {
		service := newService(t)
		mustStart(t, service)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if err := service.Start(ctx); err != ErrAlreadyStarted {
			t.Errorf("expected ErrAlreadyStarted, got %v", err)
		}
	})

	t.Run("Start_then_StartAsync", func(t *testing.T) {
		service := newService(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() { _ = service.Start(ctx) }()
		time.Sleep(20 * time.Millisecond)
		errChan := service.StartAsync()
		select {
		case err := <-errChan:
			if err != ErrAlreadyStarted {
				t.Errorf("expected ErrAlreadyStarted, got %v", err)
			}
		default:
			t.Error("expected ErrAlreadyStarted on channel")
		}
		cancel()
		_ = service.Shutdown()
	})
}

// TestConcurrentShutdownIdempotent asserts many concurrent Shutdown calls are
// safe and idempotent (run with -race).
func TestConcurrentShutdownIdempotent(t *testing.T) {
	service := newService(t)
	mustStart(t, service)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := service.Shutdown(); err != nil {
				t.Errorf("unexpected shutdown error: %v", err)
			}
		}()
	}
	wg.Wait()

	if service.state.Load() != stateStopped {
		t.Errorf("expected state stopped, got %d", service.state.Load())
	}
	// A further call is still a no-op.
	if err := service.Shutdown(); err != nil {
		t.Errorf("idempotent shutdown should return nil, got %v", err)
	}
}

// TestStartupCompleteAfterShutdownNoOp asserts StartupComplete after shutdown
// does not revive readiness (F5 fix).
func TestStartupCompleteAfterShutdownNoOp(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()
	if !service.IsReady() {
		t.Fatal("service should be ready before shutdown")
	}
	_ = service.Shutdown()
	// StartupComplete after shutdown is a no-op; readiness stays false.
	service.StartupComplete()
	if service.IsReady() {
		t.Error("service should not be ready after shutdown")
	}
	resp := serveReq(service, http.MethodGet, "/health/ready")
	assertStatus(t, resp, http.StatusServiceUnavailable)
}

// TestNilProbeRejected asserts nil probes panic at both call sites (F10 fix).
func TestNilProbeRejected(t *testing.T) {
	t.Run("WithReadyProbe", func(t *testing.T) {
		assertPanic(t, func() { New(WithReadyProbe(nil)) })
	})
	t.Run("AddReadyProbe", func(t *testing.T) {
		service := New()
		assertPanic(t, func() { service.AddReadyProbe(nil) })
	})
}

// TestMethodNotAllowedAllowHeader asserts 405 responses include the Allow
// header (F21 fix) for unsupported methods.
func TestMethodNotAllowedAllowHeader(t *testing.T) {
	service := New()
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		for _, endpoint := range []string{"/health/live", "/health/ready", "/health/startup"} {
			resp := serveReq(service, method, endpoint)
			assertStatus(t, resp, http.StatusMethodNotAllowed)
			if got := resp.Header().Get("Allow"); got != "GET, HEAD" {
				t.Errorf("expected Allow 'GET, HEAD' for %s %s, got %q", method, endpoint, got)
			}
		}
	}
}

// TestHealthResponseHeaders asserts the hardening headers are present (F23 fix).
func TestHealthResponseHeaders(t *testing.T) {
	service := newService(t)
	mustStart(t, service)
	service.StartupComplete()
	for _, endpoint := range []string{"/health/live", "/health/ready", "/health/startup"} {
		resp := serveReq(service, http.MethodGet, endpoint)
		if got := resp.Header().Get("Cache-Control"); got != "no-store, no-cache, must-revalidate" {
			t.Errorf("expected Cache-Control, got %q for %s", got, endpoint)
		}
		if got := resp.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("expected X-Content-Type-Options nosniff, got %q for %s", got, endpoint)
		}
		if got := resp.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Errorf("expected Content-Type, got %q for %s", got, endpoint)
		}
	}
}

// TestProbeCancellationOnShutdown asserts in-flight probes are cancelled when
// Shutdown is called (F3 fix).
func TestProbeCancellationOnShutdown(t *testing.T) {
	cancelled := make(chan struct{})
	service := newService(t, WithReadyProbe(func(ctx context.Context) error {
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}))
	mustStart(t, service)
	service.StartupComplete()

	// Start a readiness check in the background; it blocks inside the probe.
	go func() { _ = service.isReady(context.Background()) }()
	// Give the probe time to start blocking.
	time.Sleep(20 * time.Millisecond)

	start := time.Now()
	_ = service.Shutdown()
	select {
	case <-cancelled:
		if d := time.Since(start); d > 500*time.Millisecond {
			t.Errorf("probe cancellation took too long: %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("probe was not cancelled on shutdown")
	}
}

// TestAddReadyProbeNonBlockingWhileProbesExecute asserts AddReadyProbe does
// not block while probes are executing (F1 fix: copy under brief lock).
func TestAddReadyProbeNonBlockingWhileProbesExecute(t *testing.T) {
	probeEntered := make(chan struct{})
	probeRelease := make(chan struct{})
	service := newService(t, WithReadyProbe(func(ctx context.Context) error {
		close(probeEntered)
		<-probeRelease
		return nil
	}))
	mustStart(t, service)
	service.StartupComplete()

	// Start a readiness check that blocks inside the probe.
	go func() { _ = service.isReady(context.Background()) }()
	<-probeEntered

	// AddReadyProbe must return promptly despite the probe holding no lock.
	added := make(chan struct{})
	go func() {
		service.AddReadyProbe(func(context.Context) error { return nil })
		close(added)
	}()
	select {
	case <-added:
		// success: add did not block
	case <-time.After(200 * time.Millisecond):
		t.Fatal("AddReadyProbe blocked while probes executed")
	}

	close(probeRelease)
}

// TestStartNilContext asserts Start(nil) returns ErrNilContext without panicking.
func TestStartNilContext(t *testing.T) {
	service := New()
	if err := service.Start(nil); err != ErrNilContext { //nolint:staticcheck // SA1012: intentionally testing nil context handling
		t.Errorf("expected ErrNilContext, got %v", err)
	}
	if service.state.Load() != stateNotStarted {
		t.Errorf("state should remain notStarted, got %d", service.state.Load())
	}
}

// TestShutdownBeforeStart asserts Shutdown on a never-started service is a no-op.
func TestShutdownBeforeStart(t *testing.T) {
	service := New()
	if err := service.Shutdown(); err != nil {
		t.Errorf("expected nil, got %v", err)
	}
	if service.state.Load() != stateStopped {
		t.Errorf("expected state stopped, got %d", service.state.Load())
	}
	// Idempotent.
	if err := service.Shutdown(); err != nil {
		t.Errorf("idempotent shutdown should return nil, got %v", err)
	}
}

// TestStartupCompleteBeforeStart asserts StartupComplete before Start sets the
// signal and the startup endpoint reports 200 once serving.
func TestStartupCompleteBeforeStart(t *testing.T) {
	service := newService(t)
	service.StartupComplete()
	mustStart(t, service)
	resp := serveReq(service, http.MethodGet, "/health/startup")
	assertStatus(t, resp, http.StatusOK)
	assertBody(t, resp, "STARTED")
}

// TestProbeShortCircuit asserts probes after a failure are skipped.
func TestProbeShortCircuit(t *testing.T) {
	secondCalled := false
	service := newService(t,
		WithReadyProbe(func(context.Context) error { return errors.New("fail") }),
		WithReadyProbe(func(context.Context) error {
			secondCalled = true
			return nil
		}),
	)
	mustStart(t, service)
	service.StartupComplete()
	if service.IsReady() {
		t.Error("expected not ready")
	}
	if secondCalled {
		t.Error("second probe should have been skipped (short-circuit)")
	}
}

// TestWithProbeTimeout asserts WithProbeTimeout sets the field and ignores non-positive.
func TestWithProbeTimeout(t *testing.T) {
	service := New(WithProbeTimeout(250 * time.Millisecond))
	if service.probeTimeout != 250*time.Millisecond {
		t.Errorf("expected 250ms, got %v", service.probeTimeout)
	}
	service2 := New(WithProbeTimeout(0))
	if service2.probeTimeout != 2*time.Second {
		t.Errorf("expected default 2s when 0, got %v", service2.probeTimeout)
	}
}

// TestWithServerMergesSecureDefaults asserts WithServer fills zero-valued
// security fields while preserving overrides (F18 fix).
func TestWithServerMergesSecureDefaults(t *testing.T) {
	customServer := &http.Server{Addr: ":0"} //nolint:gosec // G112: deliberately no ReadHeaderTimeout to verify WithServer fills it in
	service := New(WithServer(customServer))
	if service.httpServer.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("expected merged ReadHeaderTimeout 5s, got %v", service.httpServer.ReadHeaderTimeout)
	}
	if service.httpServer.ReadTimeout != 10*time.Second {
		t.Errorf("expected merged ReadTimeout 10s, got %v", service.httpServer.ReadTimeout)
	}
	if service.httpServer.WriteTimeout != 10*time.Second {
		t.Errorf("expected merged WriteTimeout 10s, got %v", service.httpServer.WriteTimeout)
	}
	if service.httpServer.IdleTimeout != 120*time.Second {
		t.Errorf("expected merged IdleTimeout 120s, got %v", service.httpServer.IdleTimeout)
	}
	if service.httpServer.MaxHeaderBytes != 1<<20 {
		t.Errorf("expected merged MaxHeaderBytes 1MB, got %d", service.httpServer.MaxHeaderBytes)
	}

	// Overrides are preserved.
	overriding := &http.Server{Addr: ":0", ReadHeaderTimeout: 7 * time.Second}
	service2 := New(WithServer(overriding))
	if service2.httpServer.ReadHeaderTimeout != 7*time.Second {
		t.Errorf("expected preserved ReadHeaderTimeout 7s, got %v", service2.httpServer.ReadHeaderTimeout)
	}
	if service2.httpServer.ReadTimeout != 10*time.Second {
		t.Errorf("expected merged ReadTimeout 10s, got %v", service2.httpServer.ReadTimeout)
	}
}

// TestLifecycleStateSequence asserts the state machine transitions correctly.
func TestLifecycleStateSequence(t *testing.T) {
	service := newService(t)
	if service.state.Load() != stateNotStarted {
		t.Fatalf("expected notStarted, got %d", service.state.Load())
	}
	if service.IsReady() {
		t.Error("not ready before start")
	}

	mustStart(t, service)
	if service.state.Load() != stateRunning {
		t.Errorf("expected running, got %d", service.state.Load())
	}
	if service.IsReady() {
		t.Error("not ready before StartupComplete")
	}

	service.StartupComplete()
	if !service.IsReady() {
		t.Error("should be ready after StartupComplete")
	}

	if err := service.Shutdown(); err != nil && err != http.ErrServerClosed {
		t.Errorf("unexpected shutdown error: %v", err)
	}
	if service.state.Load() != stateStopped {
		t.Errorf("expected stopped, got %d", service.state.Load())
	}
	if service.IsReady() {
		t.Error("not ready after shutdown")
	}
}

// TestIsReadyConcurrent asserts concurrent IsReady calls are safe (run with -race).
func TestIsReadyConcurrent(t *testing.T) {
	var calls atomic.Int64
	service := newService(t, WithReadyProbe(func(context.Context) error {
		calls.Add(1)
		return nil
	}))
	mustStart(t, service)
	service.StartupComplete()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !service.IsReady() {
				t.Error("expected ready")
			}
		}()
	}
	wg.Wait()
}
