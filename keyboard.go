package makc

import (
	"context"
	"time"
)

// Keyboard exposes keyboard state and injection operations.
type Keyboard struct {
	client *Client
}

// InjectionBackend returns the backend currently used for keyboard injection.
func (k *Keyboard) InjectionBackend() KeyboardInjectionBackend {
	if k == nil || k.client == nil || k.client.backend == nil {
		return KeyboardInjectionAuto
	}
	return k.client.backend.KeyboardInjection()
}

// State returns the current state of a key.
func (k *Keyboard) State(ctx context.Context, key Key) (State, error) {
	release, err := k.acquireBackend(ctx)
	if err != nil {
		return Up, err
	}
	defer release()
	return k.client.backend.KeyState(ctx, key)
}

// Down reports whether a key is currently pressed.
func (k *Keyboard) Down(ctx context.Context, key Key) (bool, error) {
	state, err := k.State(ctx, key)
	return state.Bool(), err
}

// Press injects a key-down event.
func (k *Keyboard) Press(ctx context.Context, key Key) error {
	return k.Inject(ctx, KeyDownEvent(key))
}

// Release injects a key-up event.
func (k *Keyboard) Release(ctx context.Context, key Key) error {
	return k.Inject(ctx, KeyUpEvent(key))
}

// Tap injects a key-down followed by a key-up event.
func (k *Keyboard) Tap(ctx context.Context, key Key) error {
	return k.runPaired(ctx, KeyTapEvents(key)...)
}

// TapWithHold injects a key-down event, waits for hold, and then injects a
// key-up event.
func (k *Keyboard) TapWithHold(ctx context.Context, key Key, hold time.Duration) error {
	return k.runPaired(ctx, KeyTapEventsWithHold(key, hold)...)
}

// Combo presses keys in order and releases them in reverse order.
func (k *Keyboard) Combo(ctx context.Context, keys ...Key) error {
	return k.runPaired(ctx, ComboEvents(keys...)...)
}

// TypeText injects Unicode text. It does not depend on the active keyboard
// layout for the characters it can represent as UTF-16.
func (k *Keyboard) TypeText(ctx context.Context, text string) error {
	return k.Inject(ctx, TextEvent(text))
}

// TypeTextWithProfile injects Unicode text as per-rune events with profile
// timing between runes.
func (k *Keyboard) TypeTextWithProfile(ctx context.Context, text string, profile TypingProfile) error {
	return k.Inject(ctx, profile.Events(text)...)
}

// ScanPress injects a scan-code key-down event.
func (k *Keyboard) ScanPress(ctx context.Context, scanCode uint16, extended bool) error {
	return k.Inject(ctx, ScanCodeEvent(scanCode, Down, extended))
}

// ScanRelease injects a scan-code key-up event.
func (k *Keyboard) ScanRelease(ctx context.Context, scanCode uint16, extended bool) error {
	return k.Inject(ctx, ScanCodeEvent(scanCode, Up, extended))
}

// ScanTap injects scan-code key-down and key-up events.
func (k *Keyboard) ScanTap(ctx context.Context, scanCode uint16, extended bool) error {
	return k.runPaired(ctx,
		ScanCodeEvent(scanCode, Down, extended),
		ScanCodeEvent(scanCode, Up, extended),
	)
}

// Inject sends keyboard events. Consecutive non-pause events are sent as one
// backend batch; pause events flush the current batch and then sleep.
func (k *Keyboard) Inject(ctx context.Context, events ...KeyboardEvent) error {
	if k == nil {
		return ErrClosed
	}
	return k.client.withInput(ctx, func(ctx context.Context) error {
		return sendRawBatches(ctx, k.client, events, validateKeyboardEvent, keyboardPause, k.client.backend.InjectKeyboard, keyboardControl)
	})
}

func (k *Keyboard) runPaired(ctx context.Context, events ...KeyboardEvent) error {
	if k == nil {
		return ErrClosed
	}
	return k.client.Run(ctx, InputSequence{Steps: []InputStep{{Kind: InputStepKeyboard, Keyboard: events}}})
}

func (k *Keyboard) acquireBackend(ctx context.Context) (func(), error) {
	if k == nil {
		return nil, ErrClosed
	}
	return k.client.acquireBackend(ctx)
}

func validateKeyboardEvent(event KeyboardEvent) error {
	switch event.Kind {
	case KeyboardEventKey:
		if event.Key == KeyUnknown {
			return unsupported("unknown key")
		}
		if !event.State.valid() {
			return unsupported("unknown key state")
		}
		return nil
	case KeyboardEventScanCode:
		if event.ScanCode == 0 {
			return unsupported("unknown scan code")
		}
		if !event.State.valid() {
			return unsupported("unknown key state")
		}
		return nil
	case KeyboardEventText, KeyboardEventPause:
		return nil
	default:
		return unsupported("unknown keyboard event")
	}
}
