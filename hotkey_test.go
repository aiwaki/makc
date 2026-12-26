package makc

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func keyStroke(k Key, s State) InputEvent {
	return InputEvent{Kind: InputEventKey, Keyboard: KeyboardInputEvent{Key: k, State: s}}
}

func TestHotkeyMatcher(t *testing.T) {
	for _, k := range []Key{KeyLeftButton, KeyRightButton, KeyMiddleButton, KeyXButton1, KeyXButton2} {
		if _, err := newChord([]Key{k}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("accepted mouse trigger: %s", k)
		}
	}
	for _, bad := range [][]Key{nil, {KeyUnknown}, {Key(0xfffe)}, {KeyControl}, {KeyA, KeyB}, {KeyShift, KeyShift, KeyS}, {KeyControl, KeyLeftControl, KeyS}, {KeyRightAlt, KeyAlt, KeyS}} {
		if _, err := newChord(bad); !errors.Is(err, ErrUnsupported) {
			t.Errorf("accepted %v", bad)
		}
	}
	chord, err := newChord([]Key{KeyControl, KeyLeftShift, KeyS})
	if err != nil {
		t.Fatal(err)
	}
	ignored := keyStroke(KeyS, Down)
	ignored.Own = true
	injected := keyStroke(KeyS, Down)
	injected.Injected = true
	for i, tt := range []struct {
		e    InputEvent
		want bool
	}{
		{keyStroke(KeyA, Down), false},
		{keyStroke(KeyS, Down), false},
		{keyStroke(KeyRightControl, Down), false},
		{keyStroke(KeyRightShift, Down), false},
		{keyStroke(KeyS, Up), false},
		{keyStroke(KeyS, Down), false},
		{keyStroke(KeyS, Up), false},
		{keyStroke(KeyLeftShift, Down), false},
		{ignored, false}, {injected, false},
		{keyStroke(KeyS, Down), true},
		{keyStroke(KeyS, Down), false},
		{keyStroke(KeyS, Up), false},
		{keyStroke(KeyS, Down), true},
		{keyStroke(KeyRightControl, Up), false},
		{keyStroke(KeyS, Up), false},
		{keyStroke(KeyS, Down), false},
	} {
		if chord.match(tt.e) != tt.want {
			t.Errorf("event %d", i)
		}
	}
	if chord.down[chordPress{key: KeyA}] || chord.down[chordPress{key: KeyRightShift}] {
		t.Fatal("retained unrelated input")
	}
}

func TestHotkeyAggregatesModifiersAcrossKeyboards(t *testing.T) {
	s, err := newChord([]Key{KeyControl, KeyEscape})
	if err != nil {
		t.Fatal(err)
	}
	feed := func(device uintptr, key Key, state State) bool {
		e := keyStroke(key, state)
		e.Device = device
		return s.match(e)
	}
	feed(1, KeyLeftControl, Down)
	feed(2, KeyLeftControl, Down)
	feed(1, KeyLeftControl, Up)
	if !feed(2, KeyEscape, Down) {
		t.Fatal("second keyboard lost its modifier")
	}
	feed(1, KeyEscape, Up)
	if feed(2, KeyEscape, Down) {
		t.Fatal("unrelated release allowed a repeat")
	}
	feed(2, KeyEscape, Up)
	if !feed(1, KeyEscape, Down) {
		t.Fatal("cross-device chord lost")
	}
	feed(1, KeyEscape, Up)
	feed(2, KeyLeftControl, Up)
	if len(s.down) != 0 || feed(1, KeyEscape, Down) {
		t.Fatal("stale modifier")
	}
}

type hotkeyBackend struct {
	managedTestBackend
	events   chan InputEvent
	stats    *listenerStats
	finished chan struct{}
	lost     chan struct{}
}

func (b *hotkeyBackend) ListenInput(ctx context.Context, opts ListenOptions) (*Listener, error) {
	if opts.Mask != ListenKeyboard || opts.IncludeInjected || opts.NormalizeOwnInjected {
		return nil, errors.New("unexpected listener options")
	}
	ctx, cancel := context.WithCancel(ctx)
	done := startListenerJob(func(result chan<- error) {
		defer close(b.finished)
		defer close(b.events)
		select {
		case <-ctx.Done():
			result <- nil
		case <-b.lost:
			result <- errors.New("device disconnected")
		}
	})
	return newListener(b.events, done, cancel, b.stats), nil
}

func hotkeyClient(t *testing.T) (*Client, *hotkeyBackend) {
	t.Helper()
	b := &hotkeyBackend{events: make(chan InputEvent, 16), stats: newListenerStats(), finished: make(chan struct{}), lost: make(chan struct{})}
	c := managedTestClient(b)
	t.Cleanup(func() { _ = c.Close() })
	return c, b
}

func TestHotkeyLifetime(t *testing.T) {
	c, b := hotkeyClient(t)
	h, err := c.RegisterHotkey(nil, KeyShift, KeyF8)
	if err != nil {
		t.Fatal(err)
	}
	b.events <- keyStroke(KeyLeftShift, Down)
	for range 2 {
		b.events <- keyStroke(KeyF8, Down)
		b.events <- keyStroke(KeyF8, Up)
		select {
		case _, ok := <-h.Pressed:
			if !ok {
				t.Fatal("closed early")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no hotkey")
		}
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.Close()
			if err := h.Wait(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, ok := <-h.Pressed; ok {
		t.Fatal("unexpected repeat")
	}
	select {
	case <-b.finished:
	default:
		t.Fatal("listener still running")
	}
}

func TestEmergencyStopReleasesHeldButton(t *testing.T) {
	c, b := hotkeyClient(t)
	parent, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	guard, stop, err := c.WithEmergencyStop(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	var events []MouseEvent
	b.mouse = func(ctx context.Context, batch []MouseEvent) error {
		events = append(events, batch...)
		if batch[0].State == Down {
			b.events <- keyStroke(KeyEscape, Down)
			return nil
		}
		return ctx.Err()
	}
	r, err := c.RunWithReport(guard, Sequence().HoldButton(ButtonLeft, Sequence().Wait(time.Hour).Build()).Build())
	if !errors.Is(err, context.Canceled) || !errors.Is(context.Cause(guard), ErrEmergencyStop) || parent.Err() != nil || r.RecoveryReleases != 1 || len(events) != 2 || events[1] != MouseButtonEvent(ButtonLeft, Up) {
		t.Fatalf("err=%v cause=%v report=%+v events=%v", err, context.Cause(guard), r, events)
	}
}

type heldTriggerBackend struct{ *hotkeyBackend }

func (heldTriggerBackend) KeyState(context.Context, Key) (State, error) { return Down, nil }

func TestHotkeyHeldAtRegistration(t *testing.T) {
	_, b := hotkeyClient(t)
	chord, err := newChord([]Key{KeyEscape})
	if err != nil {
		t.Fatal(err)
	}
	l, err := listenIdleTrigger(context.Background(), heldTriggerBackend{b}, ListenOptions{Mask: ListenKeyboard}, chord)
	if l != nil || err == nil {
		t.Fatal("pre-held key armed a shortcut")
	}
	select {
	case <-b.finished:
	default:
		t.Fatal("listener leaked")
	}
}

func TestEmergencyStopFailsClosed(t *testing.T) {
	for _, loss := range []string{"dropped", "overrun", "interrupted", "closed", "parent"} {
		t.Run(loss, func(t *testing.T) {
			c, b := hotkeyClient(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			guard, stop, err := c.WithEmergencyStop(ctx, KeyControl, KeyEscape)
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			want := ErrHotkeyLost
			switch loss {
			case "dropped":
				b.stats.dropped.Add(1)
			case "overrun":
				b.stats.overruns.Add(1)
			case "interrupted":
				b.stats.interrupted.Store(true)
			case "closed":
				close(b.lost)
			case "parent":
				cancel()
				want = context.Canceled
			}
			select {
			case <-guard.Done():
				if !errors.Is(context.Cause(guard), want) {
					t.Fatal(context.Cause(guard))
				}
			case <-time.After(2 * time.Second):
				t.Fatal("guard stayed active")
			}
		})
	}
	c, _ := NewTestClient(nil)
	defer c.Close()
	if ctx, stop, err := c.WithEmergencyStop(nil); !errors.Is(err, ErrUnsupported) || ctx != nil || stop != nil {
		t.Fatal("guard without a listener")
	}
}
