package makc

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"time"
)

type managedTestBackend struct {
	sequenceTestBackend
	keyboard func(context.Context, []KeyboardEvent) error
	mouse    func(context.Context, []MouseEvent) error
	close    func() error
}

func (b *managedTestBackend) InjectKeyboard(ctx context.Context, events []KeyboardEvent) error {
	return b.keyboard(ctx, events)
}

func (b *managedTestBackend) InjectMouse(ctx context.Context, events []MouseEvent) error {
	return b.mouse(ctx, events)
}

func (b *managedTestBackend) SetKey(ctx context.Context, key Key, state State) error {
	return b.InjectKeyboard(ctx, []KeyboardEvent{KeyEvent(key, state)})
}

func (b *managedTestBackend) SetMouseButton(ctx context.Context, button MouseButton, state State) error {
	return b.InjectMouse(ctx, []MouseEvent{MouseButtonEvent(button, state)})
}

func (b *managedTestBackend) Close() error {
	if b.close != nil {
		return b.close()
	}
	return nil
}

func managedTestClient(b systemBackend) *Client {
	c := &Client{backend: b}
	c.Mouse = &Mouse{client: c}
	c.Keyboard = &Keyboard{client: c}
	return c
}

type positionTestBackend struct {
	managedTestBackend
	position func(context.Context) (Point, error)
	size     func(context.Context) (Point, error)
}

func (b *positionTestBackend) CursorPos(ctx context.Context) (Point, error) {
	return b.position(ctx)
}

func (b *positionTestBackend) ScreenSize(ctx context.Context) (Point, error) {
	return b.size(ctx)
}

func TestCloseCancelsPendingMouseQueries(t *testing.T) {
	for _, tt := range []struct {
		name  string
		query func(*Mouse, context.Context) (Point, error)
	}{
		{"Position", (*Mouse).Position},
		{"ScreenSize", (*Mouse).ScreenSize},
	} {
		t.Run(tt.name, func(t *testing.T) {
			started, stopped, abort := make(chan struct{}), make(chan struct{}), make(chan struct{})
			defer close(abort)
			read := func(ctx context.Context) (Point, error) {
				close(started)
				defer close(stopped)
				select {
				case <-ctx.Done():
					return Point{}, ctx.Err()
				case <-abort:
					return Point{}, errors.New("test stopped a blocked query")
				}
			}
			b := &positionTestBackend{position: read, size: read}
			b.close = func() error {
				select {
				case <-stopped:
					return nil
				default:
					return errors.New("backend closed before the query returned")
				}
			}
			c := managedTestClient(b)
			result := make(chan error, 1)
			go func() {
				_, err := tt.query(c.Mouse, context.Background())
				result <- err
			}()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("mouse query did not start")
			}
			closed := make(chan error, 1)
			go func() { closed <- c.Close() }()
			select {
			case err := <-closed:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("Close did not cancel the pending query")
			}
			if err := <-result; !errors.Is(err, context.Canceled) {
				t.Fatalf("mouse query returned %v, want context.Canceled", err)
			}
		})
	}
}

func TestMouseGesturesReadPositionInsideInputOperation(t *testing.T) {
	want := Point{X: 100, Y: 200}
	profile := LinearMovement(2, 0)
	for _, tt := range []struct {
		name string
		run  func(*Mouse, context.Context) error
	}{
		{"MoveToProfile", func(m *Mouse, ctx context.Context) error {
			return m.MoveToProfile(ctx, want, profile)
		}},
		{"Drag", func(m *Mouse, ctx context.Context) error {
			return m.Drag(ctx, ButtonLeft, want, profile)
		}},
		{"DragBy", func(m *Mouse, ctx context.Context) error {
			return m.DragBy(ctx, ButtonLeft, 10, 20, profile)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var end Point
			b := &positionTestBackend{}
			c := managedTestClient(b)
			c.initLife()
			b.position = func(context.Context) (Point, error) {
				if len(c.input) != 1 {
					return Point{}, errors.New("position read before reserving the input queue")
				}
				return Point{X: 90, Y: 180}, nil
			}
			b.mouse = func(_ context.Context, events []MouseEvent) error {
				for _, event := range events {
					if event.Kind == MouseEventMove {
						end = Point{X: event.Move.X, Y: event.Move.Y}
					}
				}
				return nil
			}
			if err := tt.run(c.Mouse, context.Background()); err != nil {
				t.Fatal(err)
			}
			if end != want {
				t.Fatalf("gesture ended at %+v, want %+v", end, want)
			}
		})
	}
}

func TestRunReleasesPairedHoldsAcrossSteps(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var released []string
	b := &managedTestBackend{
		keyboard: func(ctx context.Context, events []KeyboardEvent) error {
			if events[0].State == Down {
				cancel()
				return nil
			}
			if ctx.Err() != nil {
				t.Fatal("cleanup context was canceled")
			}
			released = append(released, events[0].Key.String())
			return nil
		},
		mouse: func(_ context.Context, events []MouseEvent) error {
			if events[0].State == Up {
				released = append(released, "mouse")
			}
			return nil
		},
	}
	c := managedTestClient(b)
	err := c.RunSteps(ctx,
		MouseStep(MouseButtonEvent(ButtonLeft, Down)),
		KeyboardStep(KeyDownEvent(KeyB), KeyDownEvent(KeyA)),
		PauseStep(time.Hour),
		KeyboardStep(KeyUpEvent(KeyA)),
		MouseStep(MouseButtonEvent(ButtonLeft, Up)),
	)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(released, []string{"a", "mouse"}) {
		t.Fatalf("RunSteps returned %v and released %v", err, released)
	}
	var stepErr *SequenceExecutionError
	if !errors.As(err, &stepErr) || stepErr.StepIndex != 2 || stepErr.Err != context.Canceled || stepErr.ReleaseErr != nil {
		t.Fatalf("expected cancellation before step 2 and successful release, got %+v", stepErr)
	}
}

func TestRunReportsFailedStepAndSeparateReleaseErrors(t *testing.T) {
	cause := errors.New("send failed")
	partial := &batchError{confirmed: 1, err: cause}
	releaseB := &fs.PathError{Op: "release", Path: "key b", Err: fs.ErrPermission}
	releaseA := errors.New("could not release key a")
	var released []Key
	b := &managedTestBackend{keyboard: func(_ context.Context, events []KeyboardEvent) error {
		if len(events) == 2 && events[0] == KeyDownEvent(KeyB) && events[1] == KeyDownEvent(KeyC) {
			return partial
		}
		if len(events) != 1 {
			t.Fatalf("unexpected keyboard batch: %+v", events)
		}
		if events[0] == KeyDownEvent(KeyA) {
			return nil
		}
		released = append(released, events[0].Key)
		switch events[0] {
		case KeyUpEvent(KeyB):
			return releaseB
		case KeyUpEvent(KeyA):
			return releaseA
		default:
			t.Fatalf("unexpected release: %+v", events[0])
			return nil
		}
	}}
	err := managedTestClient(b).RunSteps(context.Background(),
		KeyboardStep(KeyDownEvent(KeyA)),
		PauseStep(0),
		KeyboardStep(KeyDownEvent(KeyB), KeyDownEvent(KeyC)),
		KeyboardStep(KeyUpEvent(KeyC), KeyUpEvent(KeyB), KeyUpEvent(KeyA)),
	)
	var stepErr *SequenceExecutionError
	if !errors.As(err, &stepErr) || stepErr.StepIndex != 2 || stepErr.Err != partial {
		t.Fatalf("got %v, want the partial send error at step 2", err)
	}
	if !reflect.DeepEqual(released, []Key{KeyB, KeyA}) {
		t.Fatalf("release order = %v, want [b a]", released)
	}
	if !errors.Is(stepErr.ReleaseErr, releaseB) || !errors.Is(stepErr.ReleaseErr, releaseA) || errors.Is(stepErr.ReleaseErr, cause) {
		t.Fatalf("release error does not isolate both cleanup failures: %v", stepErr.ReleaseErr)
	}
	for _, target := range []error{cause, releaseA, releaseB, fs.ErrPermission} {
		if !errors.Is(err, target) {
			t.Errorf("errors.Is(%v) could not find %v", err, target)
		}
	}
	var sent *batchError
	var release *fs.PathError
	if !errors.As(err, &sent) || sent != partial || !errors.As(err, &release) || release != releaseB {
		t.Fatalf("errors.As could not recover both typed causes from %v", err)
	}
	for _, want := range []string{"step 2", "send failed", "release held input"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error message %q is missing %q", err, want)
		}
	}
}

func TestRunReportsFailedStepWithoutReleaseError(t *testing.T) {
	cause := errors.New("move failed")
	b := &managedTestBackend{mouse: func(context.Context, []MouseEvent) error { return cause }}
	err := managedTestClient(b).RunSteps(context.Background(), InputStep{}, MoveStep(Rel(1, 0)))
	var stepErr *SequenceExecutionError
	if !errors.As(err, &stepErr) || stepErr.StepIndex != 1 || stepErr.Err != cause || stepErr.ReleaseErr != nil {
		t.Fatalf("want step 1 with only the move failure, got %v", err)
	}
	if causes := stepErr.Unwrap(); len(causes) != 1 || causes[0] != cause || !errors.Is(err, cause) {
		t.Fatalf("unexpected causes: %v", causes)
	}
}

func TestComboReleasesOnlyConfirmedPrefix(t *testing.T) {
	sendErr := errors.New("batch failed")
	upErr := errors.New("release failed")
	var released []Key
	b := &managedTestBackend{keyboard: func(ctx context.Context, events []KeyboardEvent) error {
		if len(events) == 6 {
			return batchProgress(2, sendErr)
		}
		if len(events) != 1 || events[0].State != Up {
			t.Fatalf("unexpected batch: %v", events)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
			t.Fatal("cleanup is missing a bounded deadline")
		}
		released = append(released, events[0].Key)
		return upErr
	}}
	err := managedTestClient(b).Keyboard.Combo(context.Background(), KeyA, KeyB, KeyC)
	if !errors.Is(err, sendErr) || !errors.Is(err, upErr) || !reflect.DeepEqual(released, []Key{KeyB, KeyA}) {
		t.Fatalf("Combo returned %v and released %v", err, released)
	}
}

func TestCloseWaitsForRelease(t *testing.T) {
	pressed := make(chan struct{})
	released := make(chan struct{})
	b := &managedTestBackend{
		keyboard: func(_ context.Context, events []KeyboardEvent) error {
			if events[0].State == Down {
				close(pressed)
			} else {
				close(released)
			}
			return nil
		},
		close: func() error {
			select {
			case <-released:
				return nil
			default:
				return errors.New("backend closed before release")
			}
		},
	}
	c := managedTestClient(b)
	done := make(chan error, 1)
	go func() { done <- c.Keyboard.TapWithHold(context.Background(), KeyA, time.Hour) }()
	select {
	case <-pressed:
	case <-time.After(2 * time.Second):
		t.Fatal("key was never pressed")
	}
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("TapWithHold returned %v", err)
	}
}

func TestRawInjectLeavesHoldToCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	b := &managedTestBackend{mouse: func(_ context.Context, _ []MouseEvent) error {
		calls++
		cancel()
		return nil
	}}
	err := managedTestClient(b).Mouse.Inject(ctx,
		MouseButtonEvent(ButtonLeft, Down), MousePauseEvent(time.Hour), MouseButtonEvent(ButtonLeft, Up))
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("raw Inject returned %v after %d sends", err, calls)
	}
}
