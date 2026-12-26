package makc

import (
	"context"
	"time"
)

// Mouse exposes mouse state and injection operations.
type Mouse struct {
	client *Client
}

// InjectionBackend returns the backend currently used for mouse injection.
func (m *Mouse) InjectionBackend() MouseInjectionBackend {
	if m == nil || m.client == nil || m.client.backend == nil {
		return MouseInjectionAuto
	}
	return m.client.backend.MouseInjection()
}

// Position returns the current cursor position.
func (m *Mouse) Position(ctx context.Context) (Point, error) {
	release, err := m.acquireBackend(ctx)
	if err != nil {
		return Point{}, err
	}
	defer release()
	ctx, stop := m.client.operationContext(ctx)
	defer stop()
	return m.client.backend.CursorPos(ctx)
}

// ScreenSize returns the primary screen size in pixels, or the selected
// portal monitor's size in logical units.
func (m *Mouse) ScreenSize(ctx context.Context) (Point, error) {
	release, err := m.acquireBackend(ctx)
	if err != nil {
		return Point{}, err
	}
	defer release()
	ctx, stop := m.client.operationContext(ctx)
	defer stop()
	return m.client.backend.ScreenSize(ctx)
}

// SystemSpeed returns the operating system's configured mouse speed setting.
// On Windows this maps to SystemParametersInfo(SPI_GETMOUSESPEED) and ranges
// from 1 to 20 with 10 being the default. macOS and Linux return
// ErrUnsupported.
func (m *Mouse) SystemSpeed(ctx context.Context) (int, error) {
	release, err := m.acquireBackend(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	return m.client.backend.MouseSystemSpeed(ctx)
}

// State returns the current state of a mouse button.
func (m *Mouse) State(ctx context.Context, button MouseButton) (State, error) {
	release, err := m.acquireBackend(ctx)
	if err != nil {
		return Up, err
	}
	defer release()
	return m.client.backend.MouseButtonState(ctx, button)
}

// Down reports whether a mouse button is currently pressed.
func (m *Mouse) Down(ctx context.Context, button MouseButton) (bool, error) {
	state, err := m.State(ctx, button)
	return state.Bool(), err
}

// Move injects one mouse movement operation.
func (m *Mouse) Move(ctx context.Context, move MouseMove) error {
	return m.Inject(ctx, MouseMoveEvent(move))
}

// MoveTo moves the cursor to an absolute screen coordinate. For a selected
// portal monitor, the coordinates are logical units relative to that monitor.
func (m *Mouse) MoveTo(ctx context.Context, x, y int) error {
	return m.Move(ctx, Abs(x, y))
}

// MoveBy moves the cursor by a relative delta.
func (m *Mouse) MoveBy(ctx context.Context, dx, dy int) error {
	return m.Move(ctx, Rel(dx, dy))
}

// Press injects a button-down event.
func (m *Mouse) Press(ctx context.Context, button MouseButton) error {
	return m.Inject(ctx, MouseButtonEvent(button, Down))
}

// Release injects a button-up event.
func (m *Mouse) Release(ctx context.Context, button MouseButton) error {
	return m.Inject(ctx, MouseButtonEvent(button, Up))
}

// Click injects a button-down followed by a button-up event.
func (m *Mouse) Click(ctx context.Context, button MouseButton) error {
	return m.runPaired(ctx,
		MouseButtonEvent(button, Down),
		MouseButtonEvent(button, Up),
	)
}

// ClickWithProfile injects one or more clicks using explicit hold and
// between-click timing.
func (m *Mouse) ClickWithProfile(ctx context.Context, button MouseButton, profile ClickProfile) error {
	return m.runPaired(ctx, profile.Events(button)...)
}

// DoubleClick injects two clicks with a fixed interval between them.
func (m *Mouse) DoubleClick(ctx context.Context, button MouseButton, hold, interval time.Duration) error {
	return m.ClickWithProfile(ctx, button, DoubleClick(hold, interval))
}

// Wheel injects vertical wheel movement in detents.
func (m *Mouse) Wheel(ctx context.Context, detents int) error {
	return m.wheel(ctx, detents, MouseWheelEvent)
}

// HWheel injects horizontal wheel movement in detents.
func (m *Mouse) HWheel(ctx context.Context, detents int) error {
	return m.wheel(ctx, detents, MouseHWheelEvent)
}

func (m *Mouse) wheel(ctx context.Context, detents int, event func(int) MouseEvent) error {
	// Check before multiplication: an overflowing int could look like a
	// valid, small delta by the time the HID adapter sees the raw event.
	if m.InjectionBackend() == MouseInjectionHID && !hidInt16(detents) {
		if err := m.client.ensureReady(ctx); err != nil {
			return err
		}
		return ErrHIDRange
	}
	return m.Inject(ctx, event(detents*WheelDelta))
}

// Inject sends mouse events. Consecutive non-pause events are sent as one
// backend batch; pause events flush the current batch and then sleep.
func (m *Mouse) Inject(ctx context.Context, events ...MouseEvent) error {
	if m == nil {
		return ErrClosed
	}
	return m.client.withInput(ctx, func(ctx context.Context) error {
		return m.inject(ctx, events)
	})
}

func (m *Mouse) inject(ctx context.Context, events []MouseEvent) error {
	return sendRawBatches(ctx, m.client, events, validateMouseEvent, mousePause, m.client.backend.InjectMouse, mouseControl)
}

func (m *Mouse) runPaired(ctx context.Context, events ...MouseEvent) error {
	if m == nil {
		return ErrClosed
	}
	return m.client.Run(ctx, InputSequence{Steps: []InputStep{{Kind: InputStepMouse, Mouse: events}}})
}

// MoveToProfile moves to a point using a deterministic movement profile.
func (m *Mouse) MoveToProfile(ctx context.Context, to Point, profile MovementProfile) error {
	return m.withInputPosition(ctx, func(ctx context.Context, from Point) error {
		return m.inject(ctx, profile.Events(from, to))
	})
}

// Drag presses a button at the current cursor position, follows a deterministic
// path to the target point, and releases the button.
func (m *Mouse) Drag(ctx context.Context, button MouseButton, to Point, profile MovementProfile) error {
	return m.dragFromPosition(ctx, button, profile, func(Point) Point { return to })
}

// DragFrom moves to the start point, presses a button, follows a deterministic
// path to the end point, and releases the button.
func (m *Mouse) DragFrom(ctx context.Context, button MouseButton, from, to Point, profile MovementProfile) error {
	return m.runPaired(ctx, dragEvents(button, from, to, profile)...)
}

func dragEvents(button MouseButton, from, to Point, profile MovementProfile) []MouseEvent {
	events := []MouseEvent{
		MouseMoveEvent(Abs(from.X, from.Y)),
		MouseButtonEvent(button, Down),
	}
	events = append(events, profile.Events(from, to)...)
	return append(events, MouseButtonEvent(button, Up))
}

// DragBy drags by a relative delta from the current cursor position.
func (m *Mouse) DragBy(ctx context.Context, button MouseButton, dx, dy int, profile MovementProfile) error {
	return m.dragFromPosition(ctx, button, profile, func(from Point) Point {
		return Point{X: from.X + dx, Y: from.Y + dy}
	})
}

func (m *Mouse) dragFromPosition(ctx context.Context, button MouseButton, profile MovementProfile, target func(Point) Point) error {
	return m.withInputPosition(ctx, func(ctx context.Context, from Point) error {
		events := dragEvents(button, from, target(from), profile)
		return m.client.runInput(ctx, []InputStep{{Kind: InputStepMouse, Mouse: events}})
	})
}

// Read the starting position after earlier input operations have finished.
func (m *Mouse) withInputPosition(ctx context.Context, run func(context.Context, Point) error) error {
	if m == nil {
		return ErrClosed
	}
	return m.client.withInput(ctx, func(ctx context.Context) error {
		from, err := m.client.backend.CursorPos(ctx)
		if err != nil {
			return err
		}
		return run(ctx, from)
	})
}

func (m *Mouse) acquireBackend(ctx context.Context) (func(), error) {
	if m == nil {
		return nil, ErrClosed
	}
	return m.client.acquireBackend(ctx)
}

func validateMouseEvent(event MouseEvent) error {
	switch event.Kind {
	case MouseEventMove, MouseEventWheel, MouseEventHWheel, MouseEventPause:
		return nil
	case MouseEventButton:
		if !event.State.valid() {
			return unsupported("unknown mouse button state")
		}
		_, err := mouseButtonName(event.Button)
		return err
	default:
		return unsupported("unknown mouse event")
	}
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	return sleepUntil(ctx, duration, nil)
}

func sleepUntil(ctx context.Context, duration time.Duration, lost <-chan struct{}) error {
	if duration <= 0 {
		return nil
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	ctx = contextOrBackground(ctx)
	select {
	case <-lost:
		return ErrHIDDisconnected
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func mouseButtonName(button MouseButton) (string, error) {
	name := button.String()
	if name == "unknown" {
		return "", unsupported("unknown mouse button")
	}
	return name, nil
}
