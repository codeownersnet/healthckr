# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [2.0.0] - UNRELEASED

A breaking refactor that makes healthckr production-grade. The probe
signature now takes a `context.Context`, a guarded lifecycle state machine
prevents illegal transitions, and HTTP responses are hardened. This release
fixes numerous correctness and security bugs that affected v1.

### Breaking Changes

- **Probe signature**: `func() error` → `func(context.Context) error` for
  `WithReadyProbe` and `AddReadyProbe`. The `Probe` type alias is introduced.
  Callers must add the `ctx` parameter and should respect `ctx.Done()`.
- **Nil probes now panic**: `WithReadyProbe(nil)` and `AddReadyProbe(nil)` panic
  instead of silently no-oping. A missing check is always a caller bug.
- **`WithServer` merges secure defaults**: a custom `*http.Server` now has
  zero-valued security timeouts/limits (ReadHeaderTimeout, ReadTimeout,
  WriteTimeout, IdleTimeout, MaxHeaderBytes) filled with safe defaults;
  non-zero overrides are preserved. The provided server is mutated in place.
- **New sentinel errors**: `Start` returns `ErrAlreadyStarted` on double start
  and `ErrNilContext` when called with a nil context; `StartAsync` delivers
  `ErrAlreadyStarted` on its channel.
- **`StartupComplete` is guarded**: a no-op once shutdown has begun (it can no
  longer revive a stopped service).
- **`IsReady` requires the server to be running**: returns false unless the
  lifecycle state is `running` and `StartupComplete` was called.
- **HTTP routing**: 405 responses now include the required `Allow: GET, HEAD`
  header (via Go 1.22+ method-pattern routing); handlers no longer perform
  per-method checks.
- **Health responses** now set `Cache-Control: no-store, no-cache,
  must-revalidate` and `X-Content-Type-Options: nosniff`.

### Added

- `WithProbeTimeout` option (default 2s) bounds each probe execution.
- Lifecycle state machine (`notStarted` → `running` → `shuttingDown` →
  `stopped`) with CAS-guarded transitions.
- Per-probe panic recovery: a panicking probe is treated as a failure (503)
  and does not crash the health server.
- In-flight probes are cancelled on `Shutdown` (via a shutdown context).
- Listener-based `Start`/`StartAsync`: bind errors return immediately with no
  10ms race.
- 20 new tests covering bind failures, panicking/hanging probes, double-start,
  concurrent shutdown, lifecycle transitions, headers, and cancellation.

### Fixed

- **F1**: `IsReady` no longer holds the read lock across the probe loop; the
  probe slice is copied under a brief lock so `AddReadyProbe` never blocks.
- **F2**: per-probe timeout prevents hung probes from stalling readiness.
- **F3**: probes receive a context cancelled on timeout, client disconnect,
  and shutdown.
- **F5**: `StartupComplete`/`Shutdown` no longer overload a single boolean;
  startup and lifecycle are distinct states.
- **F8**: `Start` uses a synchronous `net.Listen` (no `time.Sleep` race).
- **F10**: nil probes are rejected (panic) rather than silently ignored.
- **F11**: `Start(nil)` returns `ErrNilContext` instead of panicking.
- **F13**: double `Start`/`StartAsync` is rejected (`ErrAlreadyStarted`).
- **F14**: `Shutdown` is idempotent and safe under concurrent calls.
- **F18**: `WithServer` can no longer silently drop Slowloris protection.
- **F21**: 405 responses include the `Allow` header.
- **F23**: health responses include `Cache-Control` and `nosniff`.
- **F24**: method checks are centralized via method-pattern routing.
- **D1**: godoc for `Start` no longer says "Run".
- **F4**: serial probe execution with short-circuit is documented.

### Documentation / CI / Build

- Go version source of truth is `go.mod` (1.26.5); CI and docs updated to match.
- `Makefile`: `ci` target now matches its comment; `lint` is reproducible
  (pinned, no `--fix`); `secure` deduplicated and pinned; added `fmt-check`
  and `govulncheck` targets; `.PHONY` corrected.
- CI: added gosec, govulncheck, and a coverage gate (>= 95%); fixed the lint job
  to use the installed golangci-lint.
- Added `.golangci.yml` linter configuration.
- README: corrected Go version, StartAsync example, pprof production warning,
  and added a v2 migration section.
- AGENTS.md: fixed Pattern A missing `time` import, corrected coverage claim,
  updated probe docs to v2, set license to MIT.

## [1.0.0] - 2025-10-22

Initial release.
