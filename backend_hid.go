package makc

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/aiwaki/makc/internal/hidbridge"
)

var (
	// ErrHIDDisconnected means the companion session is no longer usable.
	// An unacknowledged event may have executed. Do not retry it automatically.
	ErrHIDDisconnected = hidbridge.ErrDisconnected

	// ErrHIDRange reports an unrepresentable relative axis or wheel delta.
	ErrHIDRange = errors.New("makc: value outside HID protocol range")
)

// OpenHID opens a dedicated mouse and keyboard companion on a serial port.
// It requires the makc bridge protocol, not an ordinary USB input device.
// Use a device path on Linux or macOS and a COM name on Windows.
// The operator must enable the board locally and keep it enabled. The
// companion accepts relative counts, five buttons, whole wheel detents
// and mapped virtual keys. A successful command confirms a USB transfer,
// not the resulting state of a target application.
func OpenHID(port string) (*Client, error) {
	return OpenHIDContext(context.Background(), port)
}

// OpenHIDContext is OpenHID with a startup context. The caller must Close
// the client to stop lease renewal and release the companion. There is no
// automatic reconnect or fallback to desktop input.
// An incompatible protocol returns an error wrapping [ErrUnsupported].
// After [ErrHIDDisconnected], verify target state before re-arming and
// opening a fresh client. Do not retry unacknowledged input.
func OpenHIDContext(ctx context.Context, port string) (*Client, error) {
	ctx = contextOrBackground(ctx)
	link, err := hidbridge.Open(ctx, port)
	if err != nil {
		return nil, hidError(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, joinError(err, link.Close())
	}
	return newClient(&hidBackend{link: link}), nil
}

func hidError(err error) error {
	if errors.Is(err, hidbridge.ErrIncompatible) {
		return fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	return err
}

type hidLink interface {
	Send(context.Context, hidbridge.Command) (uncertain bool, err error)
	Done() <-chan struct{}
	Close() error
}

type hidBackend struct{ link hidLink }

func (b *hidBackend) Close() error                              { return hidError(b.link.Close()) }
func (*hidBackend) MouseInjection() MouseInjectionBackend       { return MouseInjectionHID }
func (*hidBackend) KeyboardInjection() KeyboardInjectionBackend { return KeyboardInjectionHID }
func (*hidBackend) InputTag() uintptr                           { return 0 }
func (*hidBackend) capabilities() Capabilities {
	return Capabilities{RelativeMove: true, MouseButtons: true, KeyInput: true}
}

func (*hidBackend) ScreenSize(context.Context) (Point, error) {
	return Point{}, unsupported("HID has no screen size")
}
func (*hidBackend) CursorPos(context.Context) (Point, error) {
	return Point{}, unsupported("HID has no cursor position")
}
func (*hidBackend) MouseSystemSpeed(context.Context) (int, error) {
	return 0, unsupported("HID has no pointer speed")
}
func (*hidBackend) KeyState(context.Context, Key) (State, error) {
	return Up, unsupported("HID cannot query keys")
}
func (*hidBackend) MouseButtonState(context.Context, MouseButton) (State, error) {
	return Up, unsupported("HID cannot query buttons")
}
func (*hidBackend) ListenInput(context.Context, ListenOptions) (*Listener, error) {
	return nil, unsupported("HID cannot listen")
}

func (b *hidBackend) MoveMouse(ctx context.Context, m MouseMove) error {
	return b.InjectMouse(ctx, []MouseEvent{MouseMoveEvent(m)})
}

func (b *hidBackend) SetMouseButton(ctx context.Context, button MouseButton, state State) error {
	return b.recoveryResult(state, b.InjectMouse(ctx, []MouseEvent{MouseButtonEvent(button, state)}))
}

func (b *hidBackend) SetKey(ctx context.Context, key Key, state State) error {
	return b.recoveryResult(state, b.InjectKeyboard(ctx, []KeyboardEvent{KeyEvent(key, state)}))
}

func (b *hidBackend) recoveryResult(state State, err error) error {
	// Recovery shares one deadline across all holds. If it expires before
	// an Up is submitted, the transport is still healthy and renewing the
	// hold. End the lease instead of waiting for a future client Close.
	if state == Up && err != nil && !errors.Is(err, ErrHIDDisconnected) {
		return errors.Join(err, ErrHIDDisconnected, b.Close())
	}
	return err
}

func (b *hidBackend) InjectMouse(ctx context.Context, events []MouseEvent) error {
	return sendHIDBatch(ctx, b.link, events, hidMouse)
}

func (b *hidBackend) InjectKeyboard(ctx context.Context, events []KeyboardEvent) error {
	return sendHIDBatch(ctx, b.link, events, hidKeyboard)
}

type hidEvent struct {
	command hidbridge.Command
	down    bool
}

// Translate the whole contiguous batch before the first write. Each
// command corresponds to one logical event, including at the range limits.
func sendHIDBatch[T any](ctx context.Context, link hidLink, events []T, encode func(T) (hidEvent, error)) error {
	batch := make([]hidEvent, len(events))
	for i, event := range events {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := encode(event)
		if err != nil {
			return &batchError{rejectedAt: i, err: err}
		}
		batch[i] = item
	}
	for i, event := range batch {
		if err := ctx.Err(); err != nil {
			return batchProgress(i, err)
		}
		uncertain, err := link.Send(ctx, event.command)
		if err != nil {
			return &batchError{confirmed: i, uncertain: uncertain, possibleDown: uncertain && event.down, err: hidError(err)}
		}
	}
	return nil
}

func hidInt16(n int) bool { return n >= math.MinInt16 && n <= math.MaxInt16 }

func validateHIDMouse(e MouseEvent) error {
	switch e.Kind {
	case MouseEventMove:
		if !e.Move.Relative {
			return unsupported("HID requires relative movement")
		}
		if !hidInt16(e.Move.X) || !hidInt16(e.Move.Y) {
			return fmt.Errorf("%w: relative axes must fit int16", ErrHIDRange)
		}
	case MouseEventButton:
		if e.Button < ButtonLeft || e.Button > ButtonX2 || !e.State.valid() {
			return unsupported("invalid HID button or state")
		}
	case MouseEventWheel, MouseEventHWheel:
		if e.Delta%WheelDelta != 0 || !hidInt16(e.Delta/WheelDelta) {
			return fmt.Errorf("%w: HID requires whole int16 wheel detents", ErrHIDRange)
		}
	default:
		return unsupported("unknown HID mouse event")
	}
	return nil
}

func hidMouse(e MouseEvent) (hidEvent, error) {
	if err := validateHIDMouse(e); err != nil {
		return hidEvent{}, err
	}
	switch e.Kind {
	case MouseEventMove:
		return hidEvent{command: hidbridge.Move(int16(e.Move.X), int16(e.Move.Y))}, nil
	case MouseEventButton:
		mask := byte(1 << (e.Button - ButtonLeft))
		return hidEvent{command: hidbridge.Button(mask, e.State == Down), down: e.State == Down}, nil
	default:
		return hidEvent{command: hidbridge.Wheel(e.Kind == MouseEventHWheel, int16(e.Delta/WheelDelta))}, nil
	}
}

func hidKeyUsage(e KeyboardEvent) (byte, error) {
	if e.Kind != KeyboardEventKey || !e.State.valid() {
		return 0, unsupported("HID requires a virtual key and state")
	}
	usage := hidUsage(e.Key)
	if usage == 0 {
		return 0, unsupported(fmt.Sprintf("no HID usage for VK %#x", uint16(e.Key)))
	}
	return usage, nil
}

func hidKeyboard(e KeyboardEvent) (hidEvent, error) {
	usage, err := hidKeyUsage(e)
	if err != nil {
		return hidEvent{}, err
	}
	return hidEvent{command: hidbridge.Key(usage, e.State == Down), down: e.State == Down}, nil
}
