package makc

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/aiwaki/makc/internal/hidbridge"
)

type fakeHIDLink struct {
	events []hidbridge.Command
	send   func(context.Context, int) (bool, error)
	closed int
	done   chan struct{}
}

func (l *fakeHIDLink) Done() <-chan struct{} { return l.done }

func (l *fakeHIDLink) Send(ctx context.Context, cmd hidbridge.Command) (bool, error) {
	l.events = append(l.events, cmd)
	if l.send != nil {
		return l.send(ctx, len(l.events)-1)
	}
	return false, nil
}

func (l *fakeHIDLink) Close() error { l.closed++; return nil }

func hidFixture(t *testing.T) (*Client, *fakeHIDLink) {
	t.Helper()
	link := new(fakeHIDLink)
	client := newClient(&hidBackend{link: link})
	t.Cleanup(func() { _ = client.Close() })
	return client, link
}

func TestHIDExplicitOnly(t *testing.T) {
	mouse, key := WithMouseInjection(MouseInjectionHID), WithKeyboardInjection(KeyboardInjectionHID)
	for _, opts := range [][]Option{{mouse}, {key}, {mouse, key}, {mouse, WithKeyboardInjection(KeyboardInjectionSendInput)}, {WithMouseInjection(MouseInjectionCGEvent), key}} {
		if client, err := Open(opts...); client != nil || !errors.Is(err, ErrUnsupported) {
			t.Fatalf("HID through Open: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if client, err := OpenHIDContext(ctx, ""); client != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open: %v", err)
	}
	for _, port := range []string{"", t.TempDir()} {
		if client, err := OpenHID(port); client != nil || err == nil {
			t.Fatalf("invalid port %q: %v", port, err)
		}
	}
	if !errors.Is(hidError(hidbridge.ErrIncompatible), ErrUnsupported) {
		t.Fatal("incompatible firmware must wrap ErrUnsupported")
	}
}

func TestHIDCapabilities(t *testing.T) {
	c, l := hidFixture(t)
	ctx := context.Background()
	caps, err := c.Capabilities(ctx)
	want := Capabilities{MouseBackend: MouseInjectionHID, KeyboardBackend: KeyboardInjectionHID, RelativeMove: true, MouseButtons: true, KeyInput: true}
	if err != nil || !reflect.DeepEqual(caps, want) || c.InputTag() != 0 || c.Keyboard.InjectionBackend().String() != "hid" || c.Mouse.InjectionBackend().String() != "hid" {
		t.Fatalf("unexpected capabilities %+v (%v)", caps, err)
	}
	_, pos := c.Mouse.Position(ctx)
	_, size := c.Mouse.ScreenSize(ctx)
	_, speed := c.Mouse.SystemSpeed(ctx)
	_, mb := c.Mouse.State(ctx, ButtonLeft)
	_, kb := c.Keyboard.State(ctx, KeyA)
	_, listen := c.Listen(ctx, ListenOptions{})
	for i, err := range []error{pos, size, speed, mb, kb, listen, c.Mouse.MoveTo(ctx, 1, 1),
		c.Keyboard.TypeText(ctx, "x"), c.Keyboard.ScanTap(ctx, 30, false),
		c.Keyboard.Inject(ctx, KeyDownEvent(KeyA), KeyDownEvent(KeySleep)),
		c.Mouse.Inject(ctx, MouseButtonEvent(ButtonLeft, Down), MouseMoveEvent(Abs(1, 2)))} {
		if !errors.Is(err, ErrUnsupported) {
			t.Errorf("case %d: %v", i, err)
		}
	}
	for i, err := range []error{c.Mouse.MoveBy(ctx, -32769, 1), c.Mouse.MoveBy(ctx, 0, 32768), c.Mouse.MoveBy(ctx, math.MaxInt, 0),
		c.Mouse.Wheel(ctx, 32768), c.Mouse.HWheel(ctx, -32769), c.Mouse.Wheel(ctx, math.MinInt),
		c.Mouse.Inject(ctx, MouseWheelEvent(60)), c.Mouse.Inject(ctx, MouseHWheelEvent(-1))} {
		if !errors.Is(err, ErrHIDRange) {
			t.Errorf("range %d: %v", i, err)
		}
	}
	if len(l.events) != 0 {
		t.Fatal("unsupported batch wrote input")
	}
}

func TestHIDTranslation(t *testing.T) {
	for k, want := range map[Key]byte{
		KeyA: 4, KeyZ: 0x1d, Key0: 0x27, Key1: 0x1e, Key9: 0x26, KeyF1: 0x3a, KeyF12: 0x45,
		KeyNumpad0: 0x62, KeyNumpad1: 0x59, KeyNumpad9: 0x61, KeyEnter: 0x28, KeyBackslash: 0x31,
		KeyLeft: 0x50, KeyShift: 0xe1, KeyLeftShift: 0xe1, KeyRightShift: 0xe5, KeyControl: 0xe0, KeyAlt: 0xe2,
		KeyRightWindows: 0xe7, KeyUnknown: 0, KeySleep: 0, KeyLeftButton: 0, Key(0x141): 0,
	} {
		if got := hidUsage(k); got != want {
			t.Errorf("%v: %x, want %x", k, got, want)
		}
	}
	c, l := hidFixture(t)
	ctx := context.Background()
	if err := c.RunSteps(ctx,
		MoveStep(Rel(-32768, 32767)),
		MouseStep(MouseButtonEvent(ButtonX2, Down), MouseWheelEvent(-120), MouseHWheelEvent(240), MouseButtonEvent(ButtonX2, Up)),
		KeyboardStep(ComboEvents(KeyRightControl, KeyA)...)); err != nil {
		t.Fatal(err)
	}
	want := []hidbridge.Command{
		hidbridge.Move(-32768, 32767), hidbridge.Button(16, true), hidbridge.Wheel(false, -1),
		hidbridge.Wheel(true, 2), hidbridge.Button(16, false), hidbridge.Key(0xe4, true), hidbridge.Key(4, true),
		hidbridge.Key(4, false), hidbridge.Key(0xe4, false),
	}
	if !reflect.DeepEqual(l.events, want) {
		t.Fatalf("events: %+v", l.events)
	}
}

func TestHIDBatchRecovery(t *testing.T) {
	for _, tt := range []struct {
		name        string
		fail        int
		uncertain   bool
		wantCleanup []hidbridge.Command
	}{
		{"rejected second down", 1, false, []hidbridge.Command{hidbridge.Key(4, false)}},
		{"lost second down", 1, true, []hidbridge.Command{hidbridge.Key(5, false), hidbridge.Key(4, false)}},
		{"lost first up", 2, true, []hidbridge.Command{hidbridge.Key(5, false), hidbridge.Key(4, false)}},
		{"lost last up", 3, true, []hidbridge.Command{hidbridge.Key(4, false)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, l := hidFixture(t)
			l.send = func(ctx context.Context, i int) (bool, error) {
				if i == tt.fail {
					return tt.uncertain, io.ErrUnexpectedEOF
				}
				if i > tt.fail && tt.uncertain {
					return false, ErrHIDDisconnected
				}
				return false, nil
			}
			err := c.Keyboard.Combo(context.Background(), KeyA, KeyB)
			var seq *SequenceExecutionError
			var partial *batchError
			if !errors.As(err, &seq) || seq.StepIndex != 0 || !errors.Is(err, io.ErrUnexpectedEOF) || !errors.As(seq.Err, &partial) ||
				partial.confirmed != tt.fail || partial.possibleDown != (tt.uncertain && tt.fail < 2) {
				t.Fatalf("incorrect progress: %+v, %v", partial, err)
			}
			if errors.Is(seq.ReleaseErr, ErrHIDDisconnected) != tt.uncertain || !reflect.DeepEqual(l.events[tt.fail+1:], tt.wantCleanup) {
				t.Fatalf("cleanup: %v, events: %+v", seq.ReleaseErr, l.events)
			}
		})
	}
}

func TestHIDLostMouseDown(t *testing.T) {
	c, l := hidFixture(t)
	l.send = func(_ context.Context, i int) (bool, error) {
		if i == 0 {
			return true, context.DeadlineExceeded
		}
		return false, ErrHIDDisconnected
	}
	err := c.Mouse.Click(context.Background(), ButtonRight)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrHIDDisconnected) ||
		!reflect.DeepEqual(l.events, []hidbridge.Command{hidbridge.Button(2, true), hidbridge.Button(2, false)}) {
		t.Fatalf("%v: %v", l.events, err)
	}
}

func TestHIDCanceledHold(t *testing.T) {
	c, l := hidFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l.send = func(ctx context.Context, i int) (bool, error) {
		if i == 0 {
			cancel()
		} else if ctx.Err() != nil {
			t.Error("release reused canceled context")
		}
		return false, nil
	}
	err := c.Keyboard.TapWithHold(ctx, KeyA, time.Hour)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(l.events, []hidbridge.Command{hidbridge.Key(4, true), hidbridge.Key(4, false)}) {
		t.Fatalf("%v: %v", l.events, err)
	}
}

func TestHIDRawCancellationWithPendingRelease(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(context.Context, *Client) error
	}{
		{"keyboard", func(ctx context.Context, c *Client) error {
			return c.Keyboard.Inject(ctx, KeyDownEvent(KeyA), KeyUpEvent(KeyA))
		}},
		{"mouse pause", func(ctx context.Context, c *Client) error {
			return c.Mouse.Inject(ctx, MouseButtonEvent(ButtonLeft, Down), MousePauseEvent(time.Hour), MouseButtonEvent(ButtonLeft, Up))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, l := hidFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.send = func(_ context.Context, _ int) (bool, error) {
				cancel()
				return false, nil
			}
			err := tt.run(ctx, c)
			if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrHIDDisconnected) ||
				l.closed != 1 || len(l.events) != 1 {
				t.Fatalf("canceled raw batch: %v, closes=%d, events=%v", err, l.closed, l.events)
			}
		})
	}
}

func TestHIDRawReleaseCancellation(t *testing.T) {
	c, l := hidFixture(t)
	if err := c.Keyboard.Press(nil, KeyA); err != nil {
		t.Fatal(err)
	}
	l.send = func(context.Context, int) (bool, error) { return false, context.DeadlineExceeded }
	err := c.Keyboard.Release(nil, KeyA)
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrHIDDisconnected) || l.closed != 1 {
		t.Fatalf("interrupted release: %v, closes=%d", err, l.closed)
	}
}

func TestHIDRawCancellationAfterReleaseKeepsLease(t *testing.T) {
	c, l := hidFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l.send = func(_ context.Context, i int) (bool, error) {
		if i == 1 {
			cancel()
		}
		return false, nil
	}
	err := c.Keyboard.Inject(ctx, KeyDownEvent(KeyA), KeyUpEvent(KeyA), KeyboardPauseEvent(time.Hour))
	if !errors.Is(err, context.Canceled) || l.closed != 0 || len(l.events) != 2 {
		t.Fatalf("cancel after release: %v, closes=%d, events=%v", err, l.closed, l.events)
	}
}

func TestHIDModifierAliasRecovery(t *testing.T) {
	for _, pair := range [][2]Key{
		{KeyShift, KeyLeftShift}, {KeyLeftControl, KeyControl}, {KeyAlt, KeyLeftAlt},
		{KeyShift, KeyRightShift},
	} {
		t.Run(pair[0].String()+"/"+pair[1].String(), func(t *testing.T) {
			c, l := hidFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l.send = func(_ context.Context, i int) (bool, error) {
				if i == 0 {
					cancel()
				}
				return false, nil
			}
			err := c.RunSteps(ctx, KeyboardStep(KeyDownEvent(pair[0])), KeyboardStep(KeyUpEvent(pair[1])))
			want := []hidbridge.Command{hidbridge.Key(hidUsage(pair[0]), true)}
			if pair[1] != KeyRightShift {
				want = append(want, hidbridge.Key(hidUsage(pair[0]), false))
			}
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(l.events, want) {
				t.Fatalf("recovery: %v, events: %+v, want %+v", err, l.events, want)
			}
		})
	}
}

func TestHIDExpiredRecoveryStopsLease(t *testing.T) {
	for _, mouse := range []bool{false, true} {
		l := new(fakeHIDLink)
		b := &hidBackend{link: l}
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		var err error
		if mouse {
			err = b.SetMouseButton(ctx, ButtonLeft, Up)
		} else {
			err = b.SetKey(ctx, KeyA, Up)
		}
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrHIDDisconnected) ||
			l.closed != 1 || len(l.events) != 0 {
			t.Errorf("mouse=%t: cleanup=%v closes=%d events=%v", mouse, err, l.closed, l.events)
		}
	}
}

func TestHIDCloseInterruptsInput(t *testing.T) {
	c, l := hidFixture(t)
	started := make(chan struct{})
	l.send = func(ctx context.Context, i int) (bool, error) {
		if i == 0 {
			close(started)
			<-ctx.Done()
			return true, ctx.Err()
		}
		return false, ErrHIDDisconnected
	}
	result := make(chan error, 1)
	go func() { result <- c.Mouse.Click(context.Background(), ButtonLeft) }()
	<-started
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || !errors.Is(err, ErrHIDDisconnected) {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not interrupt the pending command")
	}
	wg.Wait()
	if l.closed != 1 || len(l.events) != 2 || !errors.Is(c.Keyboard.Press(nil, KeyA), ErrClosed) {
		t.Fatal("bad client shutdown")
	}
}

func TestHIDLeaseLossInterruptsPauses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		pause InputStep
	}{
		{"sequence", PauseStep(time.Hour)},
		{"mouse", MouseStep(MousePauseEvent(time.Hour))},
		{"keyboard", KeyboardStep(KeyboardPauseEvent(time.Hour))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, l := hidFixture(t)
			l.done = make(chan struct{})
			l.send = func(_ context.Context, i int) (bool, error) {
				if i == 0 {
					close(l.done)
					return false, nil
				}
				return false, ErrHIDDisconnected
			}
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			err := c.RunSteps(ctx, KeyboardStep(KeyDownEvent(KeyA)), tt.pause, KeyboardStep(KeyUpEvent(KeyA)))
			var seq *SequenceExecutionError
			if !errors.As(err, &seq) || seq.StepIndex != 1 || !errors.Is(seq.Err, ErrHIDDisconnected) ||
				!errors.Is(seq.ReleaseErr, ErrHIDDisconnected) || ctx.Err() != nil {
				t.Fatalf("loss during pause: %v (ctx: %v)", err, ctx.Err())
			}
		})
	}
}

func TestHIDLive(t *testing.T) {
	if os.Getenv("MAKC_TEST_HID") != "1" {
		t.Skip("requires an armed companion on a dedicated test target")
	}
	port := os.Getenv("MAKC_HID_PORT")
	if port == "" {
		t.Fatal("set MAKC_HID_PORT to the companion serial device")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := OpenHIDContext(ctx, port)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := c.Mouse.MoveBy(ctx, 1, 0); err != nil {
		t.Fatal(err)
	}
	t.Log("board acknowledged a one-count relative move; verify delivery on the target")
}
