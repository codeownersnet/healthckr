package healthckr

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TestLivenessEndpoint tests the liveness probe endpoint.
func TestLivenessEndpoint(t *testing.T) {
	service := New()
	service.setupHandlers()

	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	w := httptest.NewRecorder()

	service.handleLiveness(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected status 200, got %d", resp.StatusCode)
	}

	if string(body) != "LIVE" {
		t.Errorf("Expected body 'LIVE', got '%s'", string(body))
	}
}

// TestStartupEndpointBeforeComplete tests startup probe before StartupComplete is called.
func TestStartupEndpointBeforeComplete(t *testing.T) {
	service := New()
	service.setupHandlers()

	req := httptest.NewRequest(http.MethodGet, "/health/startup", nil)
	w := httptest.NewRecorder()

	service.handleStartup(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Expected status 503, got %d", resp.StatusCode)
	}

	if string(body) != "NOT STARTED" {
		t.Errorf("Expected body 'NOT STARTED', got '%s'", string(body))
	}
}

// TestStartupEndpointAfterComplete tests startup probe after StartupComplete is called
func TestStartupEndpointAfterComplete(t *testing.T) {
	service := New()
	service.setupHandlers()
	service.StartupComplete()

	req := httptest.NewRequest(http.MethodGet, "/health/startup", nil)
	w := httptest.NewRecorder()

	service.handleStartup(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected status 200, got %d", resp.StatusCode)
	}

	if string(body) != "STARTED" {
		t.Errorf("Expected body 'STARTED', got '%s'", string(body))
	}
}

// TestReadinessEndpointNotStarted tests readiness probe before startup
func TestReadinessEndpointNotStarted(t *testing.T) {
	service := New()
	service.setupHandlers()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	w := httptest.NewRecorder()

	service.handleReadiness(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Expected status 503, got %d", resp.StatusCode)
	}

	if string(body) != "NOT READY" {
		t.Errorf("Expected body 'NOT READY', got '%s'", string(body))
	}
}

// TestReadinessEndpointReady tests readiness probe when service is ready
func TestReadinessEndpointReady(t *testing.T) {
	service := New()
	service.setupHandlers()
	service.StartupComplete()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	w := httptest.NewRecorder()

	service.handleReadiness(w, req)

	resp := w.Result()
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected status 200, got %d", resp.StatusCode)
	}

	if string(body) != "READY" {
		t.Errorf("Expected body 'READY', got '%s'", string(body))
	}
}

// TestReadyProbeFailure tests readiness probe when a probe fails
func TestReadyProbeFailure(t *testing.T) {
	probeErr := errors.New("probe failed")
	service := New(
		WithReadyProbe(func() error {
			return probeErr
		}),
	)
	service.setupHandlers()
	service.StartupComplete()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	w := httptest.NewRecorder()

	service.handleReadiness(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Expected status 503, got %d", resp.StatusCode)
	}
}

// TestMultipleReadyProbes tests multiple readiness probes
func TestMultipleReadyProbes(t *testing.T) {
	probe1Called := false
	probe2Called := false

	service := New(
		WithReadyProbe(func() error {
			probe1Called = true
			return nil
		}),
		WithReadyProbe(func() error {
			probe2Called = true
			return nil
		}),
	)
	service.setupHandlers()
	service.StartupComplete()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	w := httptest.NewRecorder()

	service.handleReadiness(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("Expected status 200, got %d", resp.StatusCode)
	}

	if !probe1Called {
		t.Error("Expected probe1 to be called")
	}

	if !probe2Called {
		t.Error("Expected probe2 to be called")
	}
}

// TestMultipleReadyProbesOneFailure tests that one failing probe fails the whole check
func TestMultipleReadyProbesOneFailure(t *testing.T) {
	service := New(
		WithReadyProbe(func() error {
			return nil
		}),
		WithReadyProbe(func() error {
			return errors.New("probe failed")
		}),
	)
	service.setupHandlers()
	service.StartupComplete()

	req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
	w := httptest.NewRecorder()

	service.handleReadiness(w, req)

	resp := w.Result()
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("Expected status 503, got %d", resp.StatusCode)
	}
}

// TestHTTPMethodValidationGET tests that GET is accepted
func TestHTTPMethodValidationGET(t *testing.T) {
	service := New()
	service.setupHandlers()
	service.StartupComplete()

	endpoints := []string{"/health/live", "/health/ready", "/health/startup"}

	for _, endpoint := range endpoints {
		req := httptest.NewRequest(http.MethodGet, endpoint, nil)
		w := httptest.NewRecorder()

		switch endpoint {
		case "/health/live":
			service.handleLiveness(w, req)
		case "/health/ready":
			service.handleReadiness(w, req)
		case "/health/startup":
			service.handleStartup(w, req)
		}

		resp := w.Result()
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusMethodNotAllowed {
			t.Errorf("GET should be allowed for %s", endpoint)
		}
	}
}

// TestHTTPMethodValidationHEAD tests that HEAD is accepted
func TestHTTPMethodValidationHEAD(t *testing.T) {
	service := New()
	service.setupHandlers()
	service.StartupComplete()

	endpoints := []string{"/health/live", "/health/ready", "/health/startup"}

	for _, endpoint := range endpoints {
		req := httptest.NewRequest(http.MethodHead, endpoint, nil)
		w := httptest.NewRecorder()

		switch endpoint {
		case "/health/live":
			service.handleLiveness(w, req)
		case "/health/ready":
			service.handleReadiness(w, req)
		case "/health/startup":
			service.handleStartup(w, req)
		}

		resp := w.Result()
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusMethodNotAllowed {
			t.Errorf("HEAD should be allowed for %s", endpoint)
		}
	}
}

// TestHTTPMethodValidationPOST tests that POST is rejected
func TestHTTPMethodValidationPOST(t *testing.T) {
	service := New()
	service.setupHandlers()

	endpoints := []string{"/health/live", "/health/ready", "/health/startup"}

	for _, endpoint := range endpoints {
		req := httptest.NewRequest(http.MethodPost, endpoint, nil)
		w := httptest.NewRecorder()

		switch endpoint {
		case "/health/live":
			service.handleLiveness(w, req)
		case "/health/ready":
			service.handleReadiness(w, req)
		case "/health/startup":
			service.handleStartup(w, req)
		}

		resp := w.Result()
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("Expected 405 Method Not Allowed for POST to %s, got %d", endpoint, resp.StatusCode)
		}
	}
}

// TestStartupLifecycle tests the full startup lifecycle
func TestStartupLifecycle(t *testing.T) {
	service := New()

	// Before startup
	if service.IsReady() {
		t.Error("Service should not be ready before StartupComplete")
	}

	// After startup
	service.StartupComplete()
	if !service.IsReady() {
		t.Error("Service should be ready after StartupComplete")
	}

	// After shutdown
	err := service.Shutdown()
	if err != nil && err != http.ErrServerClosed {
		t.Errorf("Unexpected shutdown error: %v", err)
	}
	if service.IsReady() {
		t.Error("Service should not be ready after Shutdown")
	}
}

// TestConcurrentProbeAccess tests concurrent access to probes (run with -race)
func TestConcurrentProbeAccess(t *testing.T) {
	service := New()
	service.StartupComplete()

	var wg sync.WaitGroup

	// Simulate concurrent probe additions using the public API
	for range 10 {
		wg.Go(func() {
			service.AddReadyProbe(func() error { return nil })
		})
	}

	// Simulate concurrent IsReady calls
	for range 10 {
		wg.Go(func() {
			_ = service.IsReady()
		})
	}

	wg.Wait()
}

// TestWithAddr tests the WithAddr option
func TestWithAddr(t *testing.T) {
	service := New(WithAddr(":9090"))

	if service.httpServer.Addr != ":9090" {
		t.Errorf("Expected addr :9090, got %s", service.httpServer.Addr)
	}
}

// TestWithShutdownTimeout tests the WithShutdownTimeout option
func TestWithShutdownTimeout(t *testing.T) {
	timeout := 5 * time.Second
	service := New(WithShutdownTimeout(timeout))

	if service.shutdownTimeout != timeout {
		t.Errorf("Expected shutdown timeout %v, got %v", timeout, service.shutdownTimeout)
	}
}

// TestWithServer tests the WithServer option with custom HTTP server
func TestWithServer(t *testing.T) {
	// Create a custom server with specific settings
	customServer := &http.Server{
		Addr:              ":9999",
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       240 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    2 << 20, // 2MB
	}

	service := New(WithServer(customServer))

	// Verify the custom server is used
	if service.httpServer != customServer {
		t.Error("Expected custom server to be used")
	}

	// Verify custom settings are preserved
	if service.httpServer.Addr != ":9999" {
		t.Errorf("Expected addr :9999, got %s", service.httpServer.Addr)
	}

	if service.httpServer.ReadTimeout != 20*time.Second {
		t.Errorf("Expected ReadTimeout 20s, got %v", service.httpServer.ReadTimeout)
	}

	if service.httpServer.WriteTimeout != 20*time.Second {
		t.Errorf("Expected WriteTimeout 20s, got %v", service.httpServer.WriteTimeout)
	}

	if service.httpServer.IdleTimeout != 240*time.Second {
		t.Errorf("Expected IdleTimeout 240s, got %v", service.httpServer.IdleTimeout)
	}

	if service.httpServer.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("Expected ReadHeaderTimeout 10s, got %v", service.httpServer.ReadHeaderTimeout)
	}

	if service.httpServer.MaxHeaderBytes != 2<<20 {
		t.Errorf("Expected MaxHeaderBytes 2MB, got %d", service.httpServer.MaxHeaderBytes)
	}
}

// TestWithServerNil tests that nil server is ignored
func TestWithServerNil(t *testing.T) {
	service := New(WithServer(nil))

	// Should still have a default server
	if service.httpServer == nil {
		t.Error("Expected default server when nil is passed")
	}

	// Should have default addr
	if service.httpServer.Addr != ":8081" {
		t.Errorf("Expected default addr :8081, got %s", service.httpServer.Addr)
	}
}

// TestWithServerAndAddr tests combining WithServer and WithAddr
func TestWithServerAndAddr(t *testing.T) {
	customServer := &http.Server{
		Addr:         ":9999",
		ReadTimeout:  20 * time.Second,
		WriteTimeout: 20 * time.Second,
	}

	// WithAddr should update the address on the custom server
	service := New(WithServer(customServer), WithAddr(":7777"))

	if service.httpServer.Addr != ":7777" {
		t.Errorf("Expected addr :7777 (overridden by WithAddr), got %s", service.httpServer.Addr)
	}

	// Other custom settings should be preserved
	if service.httpServer.ReadTimeout != 20*time.Second {
		t.Errorf("Expected ReadTimeout 20s, got %v", service.httpServer.ReadTimeout)
	}
}

// TestDefaultValues tests that default values are set correctly
func TestDefaultValues(t *testing.T) {
	service := New()

	if service.httpServer.Addr != ":8081" {
		t.Errorf("Expected default addr :8081, got %s", service.httpServer.Addr)
	}

	if service.shutdownTimeout != 3*time.Second {
		t.Errorf("Expected default shutdown timeout 3s, got %v", service.shutdownTimeout)
	}

	if service.readyProbes == nil {
		t.Error("Expected readyProbes to be initialized")
	}

	// Verify HTTP server timeout defaults follow security best practices
	if service.httpServer.ReadHeaderTimeout != 5*time.Second {
		t.Errorf("Expected ReadHeaderTimeout 5s, got %v", service.httpServer.ReadHeaderTimeout)
	}

	if service.httpServer.ReadTimeout != 10*time.Second {
		t.Errorf("Expected ReadTimeout 10s, got %v", service.httpServer.ReadTimeout)
	}

	if service.httpServer.WriteTimeout != 10*time.Second {
		t.Errorf("Expected WriteTimeout 10s, got %v", service.httpServer.WriteTimeout)
	}

	if service.httpServer.IdleTimeout != 120*time.Second {
		t.Errorf("Expected IdleTimeout 120s, got %v", service.httpServer.IdleTimeout)
	}

	if service.httpServer.MaxHeaderBytes != 1<<20 {
		t.Errorf("Expected MaxHeaderBytes 1MB, got %d", service.httpServer.MaxHeaderBytes)
	}
}

// TestStartWithContext tests the Start method with context cancellation
func TestStartWithContext(t *testing.T) {
	service := New(WithAddr(":0")) // Use random port

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	errChan := make(chan error, 1)
	go func() {
		errChan <- service.Start(ctx)
	}()

	// Wait for context to be cancelled and server to shut down
	select {
	case err := <-errChan:
		if err != nil && err != http.ErrServerClosed {
			t.Errorf("Unexpected error from Start: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("Run did not return after context cancellation")
	}
}

// TestStartAsync tests the StartAsync method
func TestStartAsync(t *testing.T) {
	service := New(WithAddr(":0")) // Use random port

	errChan := service.StartAsync()

	// Give it a moment to start
	time.Sleep(50 * time.Millisecond)

	// Shutdown
	err := service.Shutdown()
	if err != nil && err != http.ErrServerClosed {
		t.Errorf("Unexpected shutdown error: %v", err)
	}

	// Check for startup errors
	select {
	case err := <-errChan:
		if err != nil {
			t.Errorf("Unexpected error from StartAsync: %v", err)
		}
	case <-time.After(500 * time.Millisecond):
		// No error, which is fine
	}
}

// TestAddReadyProbe tests adding probes dynamically
func TestAddReadyProbe(t *testing.T) {
	service := New()
	service.StartupComplete()

	// Initially should be ready with no probes
	if !service.IsReady() {
		t.Error("Service should be ready with no probes")
	}

	// Add a passing probe
	service.AddReadyProbe(func() error {
		return nil
	})

	if !service.IsReady() {
		t.Error("Service should be ready with passing probe")
	}

	// Add a failing probe
	service.AddReadyProbe(func() error {
		return errors.New("probe failed")
	})

	if service.IsReady() {
		t.Error("Service should not be ready with failing probe")
	}
}

// TestAddReadyProbeAfterStart tests adding probes after server starts
func TestAddReadyProbeAfterStart(t *testing.T) {
	service := New(WithAddr(":0"))
	service.setupHandlers()
	service.StartupComplete()

	// Start the server
	errChan := service.StartAsync()
	defer func() {
		if err := service.Shutdown(); err != nil && err != http.ErrServerClosed {
			t.Errorf("Shutdown error: %v", err)
		}
	}()

	time.Sleep(50 * time.Millisecond)

	// Should be ready initially
	if !service.IsReady() {
		t.Error("Service should be ready initially")
	}

	// Add probe after server has started
	probeCalled := false
	service.AddReadyProbe(func() error {
		probeCalled = true
		return nil
	})

	// Check readiness - new probe should be called
	if !service.IsReady() {
		t.Error("Service should be ready with new probe")
	}

	if !probeCalled {
		t.Error("New probe should have been called")
	}

	// Check for startup errors
	select {
	case err := <-errChan:
		if err != nil {
			t.Errorf("Unexpected error from StartAsync: %v", err)
		}
	default:
		// No error yet, which is fine
	}
}

// TestConcurrentProbeAdditionAndExecution tests concurrent probe additions and executions
func TestConcurrentProbeAdditionAndExecution(t *testing.T) {
	service := New()
	service.StartupComplete()

	var wg sync.WaitGroup
	stopChan := make(chan bool)

	// Continuously add probes in background
	wg.Go(func() {
		for {
			select {
			case <-stopChan:
				return
			default:
				service.AddReadyProbe(func() error {
					time.Sleep(1 * time.Millisecond) // Simulate slow probe
					return nil
				})
				time.Sleep(5 * time.Millisecond)
			}
		}
	})

	// Continuously execute IsReady checks
	wg.Go(func() {
		for {
			select {
			case <-stopChan:
				return
			default:
				_ = service.IsReady()
				time.Sleep(2 * time.Millisecond)
			}
		}
	})

	// Let it run for a bit
	time.Sleep(100 * time.Millisecond)

	// Stop both goroutines
	close(stopChan)
	wg.Wait()

	// Final check - should still be ready
	if !service.IsReady() {
		t.Error("Service should be ready after concurrent operations")
	}
}
