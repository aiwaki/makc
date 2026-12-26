package makc

import (
	"context"
	"errors"
	"time"
)

// ErrEmergencyStop is the context cause when the configured stop chord fires.
var ErrEmergencyStop = errors.New("makc: emergency stop")

// ErrHotkeyLost means the listener stopped unexpectedly or reported lost
// events. Re-register before relying on the shortcut again.
var ErrHotkeyLost = errors.New("makc: hotkey listener lost")

// Hotkey observes a system-wide chord while its keyboard listener is active.
// It does not reserve or suppress the keys. Notifications contain no input
// data. Multiple presses coalesce while one notification is pending.
type Hotkey struct {
	Pressed <-chan struct{}
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

// Close requests shutdown. Use Wait to wait for listener cleanup.
func (h *Hotkey) Close() {
	if h != nil && h.cancel != nil {
		h.cancel()
	}
}

// Wait returns the listener result. Concurrent and repeated calls are safe.
func (h *Hotkey) Wait() error {
	if h == nil || h.done == nil {
		return nil
	}
	<-h.done
	return h.err
}

// RegisterHotkey starts a keyboard-only listener with the platform default
// backend and its usual permission requirements. Supply zero or more
// modifiers followed by one non-modifier trigger. Extra modifiers are
// allowed. Generic Shift, Control and Alt match either side. A modifier
// already down at registration must be pressed again to be observed.
func (c *Client) RegisterHotkey(ctx context.Context, keys ...Key) (*Hotkey, error) {
	return c.watchChord(ctx, keys, nil)
}

// WithEmergencyStop returns a child context canceled by the chord (Escape
// by default), listener loss or parent cancellation. Pass this context to
// Run or other cancelable operations; inspect context.Cause for the reason.
// Always call the returned cancel function. This is cooperative, not a
// hardware interlock. It cannot interrupt an in-flight native call.
func (c *Client) WithEmergencyStop(parent context.Context, keys ...Key) (context.Context, context.CancelFunc, error) {
	if len(keys) == 0 {
		keys = []Key{KeyEscape}
	}
	ctx, cancel := context.WithCancelCause(contextOrBackground(parent))
	if _, err := c.watchChord(ctx, keys, cancel); err != nil {
		cancel(err)
		return nil, nil, err
	}
	return ctx, func() { cancel(context.Canceled) }, nil
}

func (c *Client) watchChord(parent context.Context, keys []Key, stop context.CancelCauseFunc) (*Hotkey, error) {
	chord, err := newChord(keys)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(contextOrBackground(parent))
	listener, err := c.listen(ctx, ListenOptions{Mask: ListenKeyboard}, &chord)
	if err != nil {
		cancel()
		return nil, err
	}
	pressed := make(chan struct{}, 1)
	h := &Hotkey{Pressed: pressed, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(h.done)
		defer close(pressed)
		defer cancel()
		reason := chord.watch(ctx, listener, pressed, stop != nil)
		// Cancel before waiting for native cleanup: a slow listener must
		// not postpone releasing a key held by an interrupted sequence.
		if stop != nil && reason != nil {
			stop(reason)
		}
		listener.Close()
		h.err = joinError(reason, listener.Wait())
	}()
	return h, nil
}

type chordState struct {
	modifiers map[Key]bool
	trigger   Key
	down      map[chordPress]bool
}

// Evdev exposes a device per keyboard. A release must clear only its
// own press, while the chord can use a modifier held on any keyboard.
type chordPress struct {
	key    Key
	device uintptr
}

func modifierFamily(k Key) Key {
	switch k {
	case KeyLeftControl, KeyRightControl, KeyControl:
		return KeyControl
	case KeyLeftShift, KeyRightShift, KeyShift:
		return KeyShift
	case KeyLeftAlt, KeyRightAlt, KeyAlt:
		return KeyAlt
	case KeyLeftWindows, KeyRightWindows:
		return k
	default:
		return KeyUnknown
	}
}

func newChord(keys []Key) (chordState, error) {
	var s chordState
	if len(keys) == 0 {
		return s, unsupported("missing hotkey trigger")
	}
	s.trigger = keys[len(keys)-1]
	switch s.trigger {
	case KeyLeftButton, KeyRightButton, KeyMiddleButton, KeyXButton1, KeyXButton2:
		return s, unsupported("a mouse button cannot trigger a keyboard shortcut")
	}
	if s.trigger == KeyUnknown || s.trigger.String() == "unknown" || modifierFamily(s.trigger) != KeyUnknown {
		return s, unsupported("hotkey requires a named non-modifier trigger")
	}
	s.modifiers = make(map[Key]bool)
	s.down = make(map[chordPress]bool)
	for _, k := range keys[:len(keys)-1] {
		family := modifierFamily(k)
		if family == KeyUnknown || s.modifiers[k] || s.modifiers[family] {
			return s, unsupported("invalid or duplicate hotkey modifier")
		}
		if family == k {
			for other := range s.modifiers {
				if modifierFamily(other) == family {
					return s, unsupported("overlapping hotkey modifiers")
				}
			}
		}
		s.modifiers[k] = true
	}
	return s, nil
}

// Low-level Windows hooks do not distinguish repeats. Check the trigger
// after installing the listener so a pre-held key cannot start a chord.
func listenIdleTrigger(ctx context.Context, b systemBackend, opts ListenOptions, chord chordState) (*Listener, error) {
	listener, err := b.ListenInput(ctx, opts)
	if err != nil {
		return nil, err
	}
	state, err := b.KeyState(ctx, chord.trigger)
	if err == nil && state == Up {
		return listener, nil
	}
	if err == nil {
		err = errors.New("makc: release the hotkey trigger before registering")
	}
	listener.Close()
	return nil, joinError(err, listener.Wait())
}

func chordLost(l *Listener) bool {
	return l.Stats().Dropped != 0 || l.Overruns() != 0 || (l.stats != nil && l.stats.interrupted.Load())
}

// supports requires the listener's actual key mapping, not the injection
// mapping. A generic modifier can be satisfied by either physical side.
func (s chordState) supportedBy(keys map[Key]bool) bool {
	if !keys[s.trigger] {
		return false
	}
	for k := range s.modifiers {
		if !keys[k] {
			return false
		}
	}
	return true
}

func (s *chordState) match(e InputEvent) bool {
	if e.Kind != InputEventKey || e.Injected || e.LowerIntegrityInjected || e.Own || !e.Keyboard.State.valid() {
		return false
	}
	k := e.Keyboard.Key
	// Never retain unrelated key events, even as a pressed-key set.
	if k != s.trigger && !s.modifiers[k] && !s.modifiers[modifierFamily(k)] {
		return false
	}
	press := chordPress{k, e.Device}
	if e.Keyboard.State == Up {
		delete(s.down, press)
		return false
	}
	if s.down[press] {
		return false
	}
	s.down[press] = true
	if k != s.trigger {
		return false
	}
	for modifier := range s.modifiers {
		matched := false
		for held := range s.down {
			if held.key == modifier || modifierFamily(held.key) == modifier {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (s *chordState) watch(ctx context.Context, l *Listener, pressed chan<- struct{}, oneShot bool) error {
	// An evdev overrun need not be followed by another delivered event.
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if chordLost(l) {
			return ErrHotkeyLost
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		case e, open := <-l.Events:
			if ctx.Err() != nil {
				return nil
			}
			if !open || chordLost(l) {
				return ErrHotkeyLost
			}
			if s.match(e) {
				if oneShot {
					return ErrEmergencyStop
				}
				select {
				case pressed <- struct{}{}:
				default:
				}
			}
		}
	}
}
