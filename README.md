# makc

<p align="center">
  <img src=".github/assets/mascot.png" alt="makc mascot — a Go gopher with robot arms" width="200">
</p>

<p align="center">
  <strong>Pronounced <code>mak-see</code></strong> —
  <strong>M</strong>ouse <strong>A</strong>nd <strong>K</strong>eyboard <strong>C</strong>ontrol for Go.
</p>

<p align="center">
  <a href="https://github.com/aiwaki/makc/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/aiwaki/makc/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://pkg.go.dev/github.com/aiwaki/makc"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/aiwaki/makc.svg"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/aiwaki/makc"></a>
</p>

Synthesize mouse and keyboard input on Windows, macOS, and Linux from a single
Go API. No cgo, no embedded DLL — just `purego`, `x/sys/windows`, and
`x/sys/unix`.

Use it for desktop automation, accessibility tools, integration tests, and
custom input tools.

---

## Install

```sh
go get github.com/aiwaki/makc@v1.0.0
```

Requires Go 1.23+. The [1.x compatibility policy](docs/compatibility.md)
covers the public Go API, JSON v1 scenarios and platform limitations.
The experimental HID backend has not been tested on physical hardware.
Live Wayland qualification is pending.

On recent macOS releases, Go 1.23 may need `-ldflags=-B=gobuildid` to
produce a binary with the Mach-O UUID required by the system loader.

---

## Quick start

```go
package main

import (
	"context"
	"log"
	"time"

	"github.com/aiwaki/makc"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := makc.OpenContext(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	if err := client.Mouse.MoveBy(ctx, 10, 0); err != nil {
		log.Fatal(err)
	}
}
```

`OpenContext` uses its context during startup. Pass a context to each
operation to set its deadline. See [platform setup](#platform-setup) for
desktop permissions and backend selection.

### A few more recipes

```go
// Move the cursor 100 pixels right and down.
client.Mouse.MoveBy(ctx, 100, 100)

// Type text on a backend with Unicode text support.
client.Keyboard.TypeText(ctx, "hello, world")

// Move focus to the previous control in the active app.
client.Keyboard.Combo(ctx, makc.KeyLeftShift, makc.KeyTab)

// Drag to (500, 500) along a reproducible curve.
client.Mouse.Drag(ctx, makc.ButtonLeft, makc.Point{X: 500, Y: 500},
	makc.NaturalMovement(40, 250*time.Millisecond, 42))
```

### Listening to input

```go
listener, err := client.Listen(ctx, makc.ListenOptions{Mask: makc.ListenAll})
if err != nil { log.Fatal(err) }
defer listener.Close()

for event := range listener.Events {
	if event.Kind == makc.InputEventMouseButton {
		log.Printf("button %s state %s", event.Mouse.Button, event.Mouse.State)
	}
}
```

`Listen` supports Windows hooks and Raw Input, Linux evdev, and macOS
CGEventTap. `Stats().Dropped` counts events lost to a full Go channel.
`Overruns()` counts evdev kernel overruns separately. `Listener.Close()`
requests shutdown, and `Wait()` returns after cleanup and channel closure.
On Windows low-level hooks, `ListenOptions.ScrubInjectedFlags` clears the
`INJECTED` bits in the hook payload before the next hook in the chain sees it,
while this listener's own `InputEvent` keeps the original flags.

### Hotkeys and cancellation

`client.RegisterHotkey(ctx, makc.KeyControl, makc.KeyF8)` watches a global
chord while the listener is open. It doesn't reserve or swallow the keys.
Read from `hotkey.Pressed` for notifications (no key payloads), and call
`hotkey.Close()` then `hotkey.Wait()` when finished. One notification
is buffered; repeated presses coalesce until you receive it.

For a stop key, use a child context. This example assumes a previously
opened client and a reviewed sequence. **RunChecked sends real input on
a real client.**

```go
guard, stop, err := client.WithEmergencyStop(ctx) // Escape
if err != nil {
    return err // No listener: do not run unguarded.
}
defer stop()
err = client.RunChecked(guard, seq)
if errors.Is(context.Cause(guard), makc.ErrEmergencyStop) {
    log.Print("Stopped by Escape")
}
return err
```

Both helpers require the default keyboard listener and its permissions.
On Linux at least one readable evdev device must advertise the complete
chord. Mice with only button codes and makc's own virtual keyboard do
not qualify. Re-register after disconnecting a participating keyboard.
Release the trigger before registration. Press the modifiers after
registration, then the trigger. Extra modifiers
are allowed. Tagged own and marked injected events are ignored where the
backend can identify them. A lost listener, dropped events or an overrun
cancel the guard with `ErrHotkeyLost`. Cancellation is cooperative: it
cannot interrupt a blocked native call or guarantee delivery of a key.
HID and test clients have no keyboard listener.

---

## Platform setup

**Windows.** Nothing to install. The library picks `InjectMouseInput` /
`InjectKeyboardInput` when the running build of `user32.dll` exports them and
falls back to `SendInput` otherwise. No admin needed for normal injection;
some elevated targets reject input from non-elevated callers — same as any
SendInput-based tool. Raw Input registration is exclusive per device class
within a process. Select low-level hooks when your application owns an
overlapping Raw Input registration.

**macOS.** Add your binary (or your terminal during dev) to **System Settings
→ Privacy & Security → Accessibility**. Without it, `Open()` succeeds but
injection returns an error pointing you at the missing permission. For
listening, grant **Input Monitoring** in the same settings pane.

**Linux (X11).** Either run with access to `/dev/uinput` (uncommon for
non-root users) or run this once and re-login:

```sh
sudo bash scripts/linux-uinput-permissions.sh "$USER"
```

That installs a udev rule giving the dedicated `makc-uinput` group access to
`/dev/uinput` only. Listening and key/button state queries read
`/dev/input/event*` and require separate permission. The script does not add
users to `input` or remove existing memberships from a previous installation.

**Linux (Wayland).** Use the XDG desktop portal backend:

```go
client, err := makc.OpenContext(ctx,
    makc.WithMouseXDGPortal(),
    makc.WithKeyboardXDGPortal(),
)
```

Opening a portal client can show a dialog asking the user to grant pointer or
keyboard access. The granted session lasts for the lifetime of the client.
Add `makc.WithPortalAbsolutePointer()` to select one monitor through the
dialog. With that option, `MoveTo` and `DragFrom` take logical coordinates
relative to the selected monitor. Use `Capabilities` to check whether the
portal supplied the monitor size. Use `DragFrom` when you can supply both
endpoints, since the portal provides no cursor position in that coordinate
space.

---

## Picking a backend

`makc.Open()` defaults to the right thing per OS. Override only if you need to.

| Platform | Default | Alternatives |
| --- | --- | --- |
| Windows | `MouseInjectionAuto` → `InjectMouseInput` if available, else `SendInput` | `WithMouseSendInput()`, `WithMouseInjectMouseInput()` |
| macOS | CoreGraphics `CGEvent` | No other platform backend |
| Linux | `/dev/uinput` | `WithMouseXDGPortal()` for Wayland |
| External HID (all three) | Never selected by Auto | `OpenHID(port)` for both devices |

The platform backends have corresponding keyboard options.

| Operation | Windows | macOS | Linux uinput | Linux portal | HID companion |
| --- | --- | --- | --- | --- | --- |
| Relative move and buttons | Yes | Yes | Yes | Pointer grant | Yes |
| Absolute move | Yes | Yes | X11 display | Selected monitor | No |
| Key input | Yes | Yes | Yes | Keyboard grant | Mapped keys |
| Unicode text | Yes | Yes | Unavailable | Unavailable | No |
| Listen | Hooks / Raw Input | CGEventTap | evdev | evdev with device access | No |

`client.Capabilities(ctx)` reports what the current client is configured to
support. Desktop permissions, device access, and the active session can
still affect an individual call.

A few useful tuning hints:

```go
// Disable Windows' mouse-move coalescing for high-frequency injection.
makc.WithMouseMotion(makc.MouseMotionNoCoalesce)

// Multi-monitor absolute coordinates against the virtual desktop.
makc.WithMouseMotion(makc.MouseMotionVirtualDesk)

// Tag injected events so listeners can identify your own input.
makc.WithInputTag(0xCAFE)
```

### Displays and image coordinates

`client.Mouse.Displays(ctx)` returns a snapshot, primary surface first.
Windows and macOS report individual displays. The origin can be negative.
X11 reports one root screen; a portal with a selected monitor reports
only that monitor, starting at (0, 0). Missing geometry, HID and headless
clients return `ErrUnsupported`. The existing `ScreenSize` query is unchanged.

```go
displays, err := client.Mouse.Displays(ctx)
if err != nil {
    return err
}
// Pixel (900, 600) in an uncropped image of the primary display.
point, err := displays[0].PointFromImage(
    makc.Point{X: 900, Y: 600}, makc.Point{X: 3024, Y: 1964},
)
if err != nil {
    return err
}
fmt.Println(point) // (450, 300) on a 1512 x 982 surface at (0, 0)
```

Use the actual image dimensions, not a guessed Retina or DPI multiplier.
The helper does not take screenshots or move the pointer. Refresh the
snapshot and image after a layout change. Keep the same Windows DPI
awareness for queries and moves; makc does not change it. Select
`WithMouseMotion(MouseMotionVirtualDesk)` when opening a Windows client
for absolute moves across screens.

### External USB HID companion (experimental)

For an authorized test rig, accessible workstation or KVM, use a board
that implements the [firmware contract](docs/hid-firmware.md). The
[makc-hid-firmware](https://github.com/aiwaki/makc-hid-firmware) repository
contains the Raspberry Pi Pico (RP2040) reference implementation, wiring
and build instructions. Hold the board's local enable switch and open
its serial port, not a keyboard or mouse device node.

```go
func move(ctx context.Context, port string) error {
    c, err := makc.OpenHIDContext(ctx, port) // e.g. COM10 or /dev/ttyACM0
    if err != nil {
        return err
    }
    err = c.Mouse.MoveBy(ctx, 1, 0)
    return errors.Join(err, c.Close())
}
```

The client owns both devices. The `hid` backend values are diagnostic only;
passing either to `Open` returns `ErrUnsupported`. No OS fallback is attempted.
Use relative counts, five buttons, whole wheel detents and mapped virtual
keys. Each axis and detent count must fit a signed 16-bit integer
(`ErrHIDRange`). There are no screen, cursor, speed or input-state queries.

An ACK confirms a USB transfer, not what the focused application did.
Always close the client. If a reply is lost, the input may already have
executed. On `ErrHIDDisconnected`, check the target, re-arm the board and
open a new client. Never replay the failed event automatically. Physical
hardware qualification is pending.

---

## Profiles and sequences

Use profiles for repeatable timing and cursor paths:

```go
// One click with a 50ms hold.
client.Mouse.ClickWithProfile(ctx, makc.ButtonLeft,
	makc.ClickWithHold(50*time.Millisecond))

// Type text with a randomized but reproducible cadence.
client.Keyboard.TypeTextWithProfile(ctx, "hello",
	makc.VariableTyping(40*time.Millisecond, 120*time.Millisecond, 42))

// Bezier-curved movement instead of teleport.
client.Mouse.MoveToProfile(ctx, makc.Point{X: 500, Y: 500},
	makc.NaturalMovement(60, 400*time.Millisecond, 42))
```

For workflows that mix moves, clicks, pauses, and typing, build an
`InputSequence`:

```go
seq := makc.NewInputSequence(
	makc.MoveStep(makc.Abs(300, 200)),
	makc.PauseStep(80*time.Millisecond),
	makc.ClickStep(makc.ButtonLeft, makc.InstantClick),
	makc.TextStep("makc", makc.InstantTyping),
)
client.Run(ctx, seq)
```

Call `seq.Validate()` to check every step before opening a client, or
`seq.DryRun()` for the per-step event counts, programmed pauses, required
backend operations, and warnings about unmatched presses or releases. Both
work offline: they do not open a backend, request permissions, or send input.
The plan describes what a sequence needs, not what the current desktop
supports. `SequenceValidationError` gives the zero-based step and event
indices. `Run` also validates the full sequence before sending any events.

```sh
go run ./examples/sequence -dry-run -click -text "hello"
```

On cancellation or an error, `Run` and paired helpers such as `TapWithHold`
and `DragFrom` attempt to release keys and buttons whose matching releases
did not complete. On Wayland this includes a press that may have reached
the portal before the reply wait was canceled. Use `errors.As` to inspect
`*makc.SequenceExecutionError`: `StepIndex` is zero-based, `Err` is the
original failure, and `ReleaseErr` is non-nil if cleanup failed. `errors.Is`
and `errors.As` can also find causes inside either failure. Validation errors
and cancellations while waiting to run do not get an execution step index.

Explicit `Press`, `Release`, and `Inject` calls give you manual control.
`Client.Close` cancels active operations and listeners before it closes the
backend.

`Fast`, `Balanced`, and `Careful` presets bundle interval timing for the most
common cases:

```go
profile := makc.BalancedInputProfile(42) // seed
client.Keyboard.TypeTextWithProfile(ctx, "hello", profile.Typing)
```

### Checking a target before sending anything

```go
builder := makc.Sequence().
    MoveBy(24, 8).
    Click(makc.ButtonLeft).
    Wait(200 * time.Millisecond).
    Type("Hello").Name("message")
seq := builder.Build()
check, err := seq.Preflight(makc.TargetHID)
for _, issue := range check.Issues {
    fmt.Println(builder.StepName(issue.StepIndex), issue)
}
// err wraps ErrUnsupported: the companion cannot type Unicode text.
// No backend was opened. Neither the move nor the click was sent.
```

Use `TargetWindows`, `TargetMacOS`, `TargetLinuxUInput`, `TargetLinuxX11`
(uinput with X11 absolute moves), `TargetLinuxPortal`, `TargetLinuxPortalMonitor`,
`TargetHID` or `TargetTest` on any host. With an open client,
`client.Preflight(ctx, seq)` checks the configured devices instead.
`client.RunChecked(ctx, seq)` refuses the entire sequence on a known
incompatibility. It **sends real input** on a real client if the check passes.
Neither check guarantees permissions, focus, delivery or atomic execution.

Use `Include(seq)` or `Repeat(n, seq)` to reuse steps, and `Hold(key, seq)`
or `HoldButton(button, seq)` for paired presses and releases. Keep the
builder to look up step labels locally. For dynamic input, `BuildChecked()`
returns a validation error or `ErrSequenceLimit`. The expanded builder is
limited to 65,536 steps, 262,144 events and 16 MiB of text. On overflow
`Build()` returns an invalid sequence, never a partial one.

### Testing without a desktop

Use `NewTestClient` instead of `Open` in tests. It uses the same execution,
cancellation, and release code as a platform client, without opening a desktop
backend or sending real input. A nil callback accepts all events. A callback
can accept only a prefix, return an error, or wait for its context to be canceled.

```go
client, recorder := makc.NewTestClient(func(ctx context.Context, batch makc.TestBatch) (int, error) {
	if len(batch.Keyboard) == 2 {
		return 1, io.ErrShortWrite // Accept the press, then fail before the release.
	}
	return batch.Len(), nil // Accept the later release attempt.
})
defer client.Close()

err := client.Keyboard.Tap(ctx, makc.KeyA)
fmt.Println(errors.Is(err, io.ErrShortWrite)) // true
fmt.Println(recorder.Batches()[1].Batch.Keyboard[0].State) // up
```

The recorder includes each attempted batch, its confirmed event count, and any
error. `Keyboard.Down` and `Mouse.Down` report in-memory state, so a failed
release leaves the control held. Device listening and display information are
unsupported. Programmed pauses still apply unless you choose virtual time:

```go
client, recorder := makc.NewTestClientWithOptions(makc.WithVirtualTime())
defer client.Close()
body := makc.Sequence().MoveBy(10, 0).Wait(time.Hour).Build()
seq := makc.Sequence().HoldButton(makc.ButtonLeft, body).Build()
recorder.CancelAfter(50 * time.Millisecond)
report, err := client.RunWithReport(ctx, seq)
// errors.Is(err, context.Canceled) == true
// report.VirtualElapsed == 50*time.Millisecond; report.RecoveryReleases == 1
```

`CancelAfter` and `TimeoutAfter` apply once to the next input operation.
Callbacks and real context deadlines still use wall time. Use
`makc.WithTestSend(send)` to combine virtual time with partial sends.

`RunWithReport` executes like `Run`, not `RunChecked`. It counts completed
steps and confirmed logical events, separates recovery attempts from
confirmed releases, and reports wall time and programmed pauses. A failure
index of -1 means no specific step or event could be identified. Event
indices include inline pauses. `DeliveryUncertain` flags ambiguous results;
`RemainingHolds` describes possible holds from this run, not measured OS
state. The report excludes text payloads. The **test recorder** retains
the supplied events, including text, so use synthetic data.

---

## API map

Common entry points:

- `makc.Open(opts...)` / `makc.OpenContext(ctx, opts...)` → `*Client`
- `makc.OpenHID(port)` / `makc.OpenHIDContext(ctx, port)` for a dedicated companion
- `Client.Mouse.{Move, MoveTo, MoveBy, Click, DoubleClick, Wheel, HWheel, Drag, Position, State, SystemSpeed, Inject}`
- `Client.Keyboard.{Tap, TapWithHold, Combo, TypeText, ScanTap, State, Inject}`
- `Client.Listen(ctx, opts)` → `*Listener` with `Events`, `Stats`, `Wait`, `Close`
- `Client.Run(ctx, sequence)` / `Client.RunSteps(ctx, steps...)`
- `InputSequence.Validate()` / `InputSequence.DryRun()` for offline checks
- `makc.Sequence()`, `InputSequence.Preflight(target)`, `Client.RunChecked` and `Client.RunWithReport`
- `makc.NewTestClient(send)` for headless execution tests and batch recording
- `Client.Capabilities(ctx)` / `Client.RuntimeInfo(ctx)` for diagnostics

Movement / timing primitives:

- `InstantMovement`, `LinearMovement`, `EaseInOutMovement`, `NaturalMovement`,
  `NaturalMovementWithJitter`
- `FixedInterval`, `VariableInterval`, `ClickProfile`, `TypingProfile`
- `InstantInputProfile`, `FastInputProfile`, `BalancedInputProfile`,
  `CarefulInputProfile`

Parsing for CLIs / config:

- `ParseKey("leftctrl")`, `ParseMouseButton("left")`

Full reference:
[pkg.go.dev/github.com/aiwaki/makc](https://pkg.go.dev/github.com/aiwaki/makc).

---

## Examples

```sh
go run ./examples/mouse
go run ./examples/keyboard
go run ./examples/sequence            # tiny relative move only by default
go run ./examples/sequence -click     # opt in to clicking
go run ./examples/sequence -text "hi"
```

---

## Scenario files

The [scenario package](scenario/) reads [JSON v1](scenario/v1.schema.json)
from the [Playground](https://aiwaki.github.io/makc/). Run these commands
from the repository root, or install the CLI with
`go install github.com/aiwaki/makc/cmd/makc@latest`.

```sh
go run ./cmd/makc inspect -target windows scenario/testdata/playground.json
go run ./cmd/makc simulate -json scenario/testdata/playground.json
go run ./cmd/makc doctor
```

All three commands are offline. Use `-` for stdin. Inspection handles
1 MiB or 1,024 steps without waiting. Simulation uses a headless client
with virtual time and enforces 64 KiB, 64 steps and 15 seconds of pauses
in total. Both cap each pause at 5 seconds. The example deliberately
interrupts a click, accepts three events and releases the held button.
This is a successful simulation, not a system delivery test. Human-readable
positions start at 1; JSON positions start at 0.

### Recording a pointer gesture

`scenario.RecordPointer(samples)` converts an explicit, application-local
take to a balanced JSON v1 document. It never opens a listener. Capture
only in a visible, opted-in surface; discard on focus loss. The returned
points use the supplied coordinates, not a system screen transform. Review
them with `scenario.SimulateVirtual(ctx, doc.Steps, scenario.Fault{})`
before any native use. See the [pointer example](scenario/#pointer-takes).

## Diagnostics

`makc-smoke` is a small CLI that opens a backend and reports what it can do
without injecting anything unless asked:

```sh
go run ./cmd/makc-smoke -runtime-info
go run ./cmd/makc-smoke -capabilities
go run ./cmd/makc-smoke -inject -dx 1 -dy 1
```

On Wayland, inspect an explicitly selected monitor session with:

```sh
go run ./cmd/makc-smoke -backend xdgportal -keyboard-backend xdgportal -portal-absolute -capabilities
```

The Linux portal handshake command can check session setup. Add `-start` to
show the permission dialog:

```sh
go run ./cmd/makc-portal-handshake
go run ./cmd/makc-portal-handshake -select-devices -start -timeout 300s
```

For full local validation, hardware test scripts, and CI smoke runs (Windows
on Parallels, Linux VMs, etc.) see [`scripts/`](scripts/) and the comments in
each script.

---

## Responsible use

Run automation only in sessions and applications you are authorized to
control. Synthetic input can reach the focused application, including when
focus changes mid-sequence. Use a dedicated test window and avoid collecting
sensitive keystrokes or sharing listener logs that contain them.

---

## Versioning, license, security

- Module path is currently `github.com/aiwaki/makc` — no `/v2` yet.
- Release notes: [CHANGELOG.md](CHANGELOG.md).
- Security policy: [SECURITY.md](SECURITY.md).
- Contributions welcome — see [CONTRIBUTING.md](CONTRIBUTING.md).

The legacy `pkg/types`, `pkg/types/buttons`, `pkg/types/keys` packages are
deprecated compatibility shims. New code should import the root
`github.com/aiwaki/makc` package directly.
