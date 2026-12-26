# Changelog

All notable changes to this project will be documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
for tagged releases.

## [Unreleased]

- Added `ListenOptions.ScrubInjectedFlags` to clear Win32 `LLMHF_INJECTED`,
  `LLMHF_LOWER_IL_INJECTED`, `LLKHF_INJECTED`, and
  `LLKHF_LOWER_IL_INJECTED` bits from low-level hook payloads before they are
  passed to the next hook. The original flags remain visible on the emitted
  `InputEvent`.

## [1.0.0] - 2026-12-26

- Published the [1.x compatibility policy](docs/compatibility.md) for
  the Go packages and [JSON v1 scenarios](scenario/README.md). The module
  path, Go 1.23 minimum and no-cgo build are unchanged.
- Added external-package contract tests for partial writes and failed
  recovery, cancellation and reuse, and recorded pointer gestures through
  JSON, dry run and virtual simulation. No migration from 0.9.0 is required.
- Fixed hotkeys with multiple keyboards. A release now clears only that
  device's press. Linux checks each participating keyboard for a pre-held
  trigger before arming the listener.
- An empty native display list now returns an error matching
  `ErrUnsupported`, including when the session has no active screen.

**Verification limits:** HID remains experimental and untested on physical
hardware. Live Wayland and physical multi-monitor setups have not been tested.
Windows observers can miss fast moves. A plan is not proof of delivery.

## [0.9.0] - 2026-12-26

- Added `Mouse.Displays` for macOS and Windows monitor geometry, the
  X11 root screen and the selected portal surface. `ScreenSize` is unchanged.
- Added `Display.Contains` and `Display.PointFromImage` for explicit
  monitor-local image scaling, negative origins and bounds checks.
  No screenshots, DPI setting changes or input are required.
- Added display boundary, snapshot, portal and opt-in native tests.

**Verification limits:** HID remains experimental and untested on physical
hardware. Live Wayland and physical multi-monitor setups have not been tested.

## [0.8.0] - 2026-12-26

- Added `Client.RegisterHotkey` for non-exclusive global shortcuts and
  `Client.WithEmergencyStop` for cooperative cancellation. Listener loss
  and reported dropped events cancel the guard. These APIs require a
  keyboard listener and do not suppress key events.
- Added `scenario.RecordPointer` to turn explicit application-local samples
  into bounded, paired JSON v1 gestures for review and replay. No global
  capture or keyboard recording is started.

**Verification limits:** HID remains experimental and untested on physical
hardware. Live Wayland has not been tested end to end.

## [0.7.0] - 2026-12-26

- Added the [scenario](scenario/) package and [JSON v1 schema](scenario/v1.schema.json)
  for offline analysis, compilation and headless simulation. The decoder
  rejects ambiguous duplicate fields, unexpected step properties and invalid
  Unicode. Analysis and replay have separate resource limits.
- Added `makc inspect` with optional target checking, `makc simulate` with
  virtual time and `makc doctor` for offline environment diagnostics.
- Added fuzz tests for the document reader and a shared Playground example.
  The Go library still requires only Go 1.23. Playground and the MCP tools
  have independent release cycles.

**Verification limits:** HID remains experimental and untested on physical
hardware. Live Wayland has not been tested end to end.

## [0.6.0] - 2026-12-26

- Added offline `InputSequence.Preflight` and open-client `Client.Preflight`.
  `RunChecked` rejects known backend incompatibilities before the first send.
- Added `RunWithReport` with zero-based failure locations, logical event
  counts, timing, uncertain delivery, recovery and possible remaining holds.
  Reports exclude text payloads. The original error chain remains available.
- Added a bounded `Sequence` builder with reusable steps, paired holds,
  repeats and local names. Added virtual time, one-shot cancellation and
  timeouts to the headless test client. Existing waits stay real by default.
- Fixed paired cleanup for generic and left modifier aliases on macOS and
  Linux. Added HID reply fuzzing and sequence allocation benchmarks.

**Verification limits:** HID remains experimental and has not been tested
on physical hardware. Live Wayland has not been tested end to end.

## [0.5.0] - 2026-12-26

- Added experimental `OpenHID` and `OpenHIDContext` for explicitly enabled
  serial/USB CDC companions on Windows, macOS and Linux. Auto selection and
  existing platform clients are unchanged.
- Added `MouseInjectionHID` and `KeyboardInjectionHID` diagnostics, mapped
  key input, five mouse buttons, signed relative moves and whole wheel
  detents. Unsupported mappings and range errors fail before the batch.
- Added acknowledged commands, bounded exchanges and a lease that requires
  autonomous release on the board. An ambiguous transfer ends the session
  without retrying input. See the [firmware contract](docs/hid-firmware.md).

**HID verification:** The HID backend is experimental. The Go client and
reference firmware were tested together over a pseudoterminal, not on
physical hardware.

**Wayland verification:** This release was not tested end to end in a live
Wayland desktop session.

## [0.4.0] - 2026-12-03

- Added offline `InputSequence.Validate()` and `DryRun()` with step counts,
  programmed pauses, backend requirements, and warnings about unpaired input.
- `Run` checks every step before sending any input. Validation errors include
  zero-based step and event locations.
- Failed steps now return `SequenceExecutionError` with a zero-based step
  index and a separate release error. Both causes remain visible through
  `errors.Is` and `errors.As`.
- Added `-dry-run` to the sequence example. It does not open a backend or report
  the contents of text events.
- Added `NewTestClient` for headless tests of partial sends, cancellation, and
  release behavior. It records attempted batches and tracks confirmed input
  state in memory without sending real input.

**Wayland verification:** This release has not been tested end to end in a live
Wayland desktop session.

## [0.3.1] - 2026-12-03

- Cancel a stalled D-Bus authentication or Hello exchange during portal startup
  without tying a successfully connected portal session to the startup context.
- Serialize Xlib access across makc clients and respect cancellation while
  waiting to enter Xlib.
- Cancel pending cursor position and screen size queries on client shutdown.
- Read the cursor position for profiled moves and drags inside the same input
  operation so queued gestures cannot use a position from an earlier operation.

**Wayland verification:** Automated tests covered cancellation during D-Bus
authentication and release after a canceled portal call. This release has
not been tested in a live Wayland desktop session.

## [0.3.0] - 2026-12-03

- Added `OpenContext` and `Client.Capabilities` for cancellable startup and
  capability reporting.
- Added opt-in absolute Wayland pointer support for a monitor selected through
  the desktop portal.
- Paired gestures and sequences attempt to release holds on failure, even
  when the Wayland portal might have applied a press without replying.
  Closing a client stops operations and waits for listener cleanup.
- Windows and macOS listeners reuse process-wide native callbacks across clients.
- Fixed Windows Raw Input ownership conflicts and mapped absolute input to
  screen coordinates. macOS listeners now report both scroll axes.
- Standardized macOS listener reports for left-side modifier keys.
- Added evdev overrun recovery and the `Listener.Overruns` counter.
- Linux state queries refresh evdev devices after hot-plug. Unsupported uinput
  scan codes return an error, and the setup script grants uinput access separately.
- Bounded movement profile sizes, fixed delay range overflow, and expanded native CI.

**Wayland verification:** Cancellation passed an automated test on a private
D-Bus session with a test portal. This release has not been tested end to end
in a live Wayland desktop session. Monitor selection, permission denial, and
the release of held input still need interactive verification.

## [0.2.0] - 2026-05-15

Quality pass: cross-platform correctness, performance, and a new Wayland
injection backend. Public API remains backward compatible; per-OS Option
helpers are added alongside the existing cross-platform constants.

### Added

- `WithMouseXDGPortal` / `WithKeyboardXDGPortal` Options route Linux
  injection through the XDG Desktop Portal RemoteDesktop interface,
  unlocking Wayland compositors. First Open call presents a one-time
  permission dialog; the granted session is reused for the lifetime of
  the Client.
- `WithMouseMotion` Option exposes Win32 `MOUSEEVENTF_MOVE_NOCOALESCE`
  and `MOUSEEVENTF_VIRTUALDESK` for high-frequency injection and
  multi-monitor absolute coordinates.
- `Mouse.SystemSpeed(ctx)` reports the OS pointer-speed setting on
  Windows (1–20 from `SPI_GETMOUSESPEED`); returns `ErrUnsupported` on
  other platforms.
- `Listener.Stats()` exposes atomic `Delivered` / `Dropped` counters so
  full-buffer drops are observable.
- macOS input listening implemented via `CGEventTap` on a dedicated
  `CFRunLoop`; previously returned `ErrUnsupported`.
- Per-OS Option helpers (`WithMouseSendInput`, `WithKeyboardCGEvent`,
  `WithMouseUInput`, …) for compile-time safety against
  wrong-platform backend selection. Cross-platform constants remain
  available.

### Fixed

- **Race on `Client.closed`.** Switched to `atomic.Bool` and gated
  backend `Close` with `sync.Once`; safe to call from multiple
  goroutines and idempotent.
- **Windows `GetLastError` reliability.** Migrated all Win32 calls to
  `windows.LazyProc.Call` so `syscall.Errno` is read from the same
  syscall site instead of a follow-up TLS read that the Go scheduler
  could interleave.
- **Windows `NewCallback` exhaustion.** Listen now allocates exactly
  three thunk slots for the lifetime of the backend (one per LL hook
  plus one raw-input WndProc) instead of per-`Listen` invocation,
  preventing eventual panic in long-running open/close loops.
- **Windows raw input cleanup.** `DefWindowProc` is now called for
  every `WM_INPUT` message regardless of `RIM_INPUT` /
  `RIM_INPUTSINK`, preventing kernel raw-input buffer accumulation.
- **macOS `CGEventTap` actually delivers events.** Source attached to
  `kCFRunLoopDefaultMode` directly (common-modes set is empty on a
  fresh non-main runloop and the source ended up attached to nothing);
  tap moved to `kCGSessionEventTap` so same-process inject→listen
  cycles produce callbacks; `CGEventTapIsEnabled` probes report
  missing Input Monitoring permission with a clear error.
- **macOS modifier-key events.** `CGEventFlagsChanged` now emits
  proper press/release events (derived from the post-change flag word
  and the changed keycode) instead of being silently dropped.
- **macOS injected/own detection.** Input tag is now stamped on every
  injected `CGEvent` (via `kCGEventSourceUserData`) and the listener
  reads `kCGEventSourceUnixProcessID` to populate `Injected`,
  matching Win32 `LLMHF_INJECTED` semantics.
- **Linux `KeyState` / `MouseButtonState` perf.** Per-call open-all-evdev
  pattern (~150 syscalls per query) replaced with a lazy fd cache
  populated once on first state query and reused.
- **Linux uinput readiness.** Replaced fixed `time.Sleep(20ms)` after
  `UI_DEV_CREATE` with `UI_GET_SYSNAME` plus sysfs polling on a
  bounded deadline; falls back to the legacy sleep on pre-3.15
  kernels.
- **Linux evdev disconnect surfacing.** Listener now returns a clear
  error when every input device disconnects mid-run instead of
  silently completing as if shutdown were requested.
- **`Listener.Wait` re-entrancy.** Repeat callers and concurrent
  callers now observe the same cached exit error instead of one
  caller draining the underlying channel and the rest blocking
  forever.

### Performance

- macOS injection: `CGEventSource` cached for the lifetime of the
  backend instead of created per event.
- Windows `Mouse.Position`: served from an atomic cursor cache
  populated by an active mouse hook listener, avoiding the
  `GetCursorPos` syscall while listening.

### Documentation

- README rewritten for first-time users: leads with a five-line
  "Hello, click" example, per-OS setup as one paragraph each,
  diagnostics relegated to brief pointers, and an explicit section
  stating that injected-flag scrubbing is out of scope.
- Mascot added to the repository.

## [0.1.2] - 2026-05-09

Code hardening release.

### Fixed

- Made `Client.Close` safe for zero-value clients.
- Made `Client.Listen` handle a nil context consistently with the rest of the
  API.
- Rejected unknown `ListenMask` bits before starting a backend listener.

### Changed

- Moved Linux-only display helper wiring behind Linux build constraints.
- Lowered the module's Go version from `1.25.0` to `1.23.0` by using
  `golang.org/x/sys v0.35.0`.

## [0.1.1] - 2026-05-09

Public repository hardening release.

### Changed

- Removed generated assistant/ECC files from the public module tree.
- Added `CONTRIBUTING.md`, `SECURITY.md`, issue templates, and a pull request
  template.
- Updated `.gitignore` to keep local assistant workspaces out of the public Go
  module.
- Updated `LICENSE` with the current maintainer copyright line.

### Repository

- Enabled GitHub Issues.
- Enabled GitHub secret scanning and push protection where available.

## [0.1.0] - 2026-05-09

Initial public rewrite release.

### Added

- New no-cgo root package API built around `Client`, `Mouse`, and `Keyboard`.
- Windows mouse injection through `InjectMouseInput` when available, with
  `SendInput` fallback.
- Windows keyboard injection through `InjectKeyboardInput` when available, with
  `SendInput` fallback.
- macOS mouse and keyboard injection through CoreGraphics `CGEvent`.
- Linux mouse and keyboard injection through `/dev/uinput`.
- Optional Linux X11 support for cursor position, screen size, and absolute
  cursor movement.
- Windows low-level hook listener and Raw Input listener backends.
- Linux evdev state and listener support.
- Mouse movement, button, wheel, drag, and batch injection helpers.
- Keyboard virtual-key, scan-code, combo, and Unicode text helpers.
- Deterministic timing profiles for clicks, typing, key holds, and cursor
  movement.
- Reusable `Instant`, `Fast`, `Balanced`, and `Careful` input profile presets.
- Seeded natural movement paths with reproducible pauses and path variation.
- `InputSequence` helpers for mixed mouse, keyboard, and pause workflows.
- Runtime diagnostics for display stacks, backend dependencies, Linux devices,
  and desktop portal hints.
- Smoke commands and Parallels helpers for local Windows, macOS, and Linux
  validation.
- Read-only Linux XDG Desktop Portal and GNOME RemoteDesktop diagnostic tools.
- String parsing helpers for key and mouse button names.
- Backwards compatibility aliases for the legacy `pkg/types`,
  `pkg/types/buttons`, and `pkg/types/keys` packages.

### Changed

- Replaced the legacy C header, embedded DLL, and `skip_hook` submodule with
  pure Go backend bindings.
- Moved the module path to `github.com/aiwaki/makc`.
- Refreshed README, examples, package overview, and exported GoDoc comments for
  the rewritten API.

### Notes

- The module path is `github.com/aiwaki/makc`; this release intentionally does
  not use a `/v2` suffix.
- Linux Wayland absolute cursor control and Unicode text injection still need a
  display-server-specific backend and currently return `ErrUnsupported`.
- GNOME/XDG Desktop Portal support is diagnostic-only in this release; a real
  libei backend remains future work.
