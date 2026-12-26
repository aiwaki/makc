package makc

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
)

// TestBatch is a batch of logical input events offered to a test backend.
// Exactly one of Mouse and Keyboard is populated. Pauses are not sent.
type TestBatch struct {
	Mouse    []MouseEvent
	Keyboard []KeyboardEvent
}

// Len returns the number of input events in the batch.
func (b TestBatch) Len() int { return len(b.Mouse) + len(b.Keyboard) }

func (b TestBatch) clone() TestBatch {
	return TestBatch{Mouse: slices.Clone(b.Mouse), Keyboard: slices.Clone(b.Keyboard)}
}

// TestSendFunc simulates the result of sending a batch. It receives a copy
// and returns how many events from the beginning were accepted, plus any
// error. Returning fewer than Len with a nil error yields io.ErrShortWrite.
// Calls are serialized and include any releases attempted after a failure.
// Respect ctx when blocking, and do not call back into the same Client.
type TestSendFunc func(ctx context.Context, batch TestBatch) (confirmed int, err error)

// TestBatchResult records an attempted batch, its confirmed prefix length,
// and its error. The batch includes events that were not accepted.
type TestBatchResult struct {
	Batch     TestBatch
	Confirmed int
	Err       error
}

// TestRecorder records the batches attempted by a test client. Its snapshots
// remain available after the client is closed.
type TestRecorder struct {
	backend *testInputBackend
}

// Batches returns an independent snapshot in call order. It is safe to call
// concurrently with input operations and from a TestSendFunc. Batches may
// contain text that was supplied to the test client.
func (r *TestRecorder) Batches() []TestBatchResult {
	if r == nil || r.backend == nil {
		return nil
	}
	b := r.backend
	b.mu.Lock()
	defer b.mu.Unlock()
	results := slices.Clone(b.batches)
	for i := range results {
		results[i].Batch = results[i].Batch.clone()
	}
	return results
}

// NewTestClient creates a client that never opens a desktop backend, requests
// permissions, or sends real input. A nil send function accepts every batch.
// Confirmed events update an in-memory cursor and the state of named keys
// and buttons. Display information and device listening are unsupported.
func NewTestClient(send TestSendFunc) (*Client, *TestRecorder) {
	return NewTestClientWithOptions(WithTestSend(send))
}

// TestOption configures only a headless client.
type TestOption func(*testInputBackend)

// WithTestSend sets the batch callback used by a test client.
func WithTestSend(send TestSendFunc) TestOption {
	return func(b *testInputBackend) { b.send = send }
}

// NewTestClientWithOptions is like NewTestClient. By default all batches
// succeed and pauses use real time.
func NewTestClientWithOptions(opts ...TestOption) (*Client, *TestRecorder) {
	b := &testInputBackend{
		buttons: make(map[MouseButton]State),
		keys:    make(map[Key]State),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return newClient(b), &TestRecorder{backend: b}
}

type testInputBackend struct {
	send  TestSendFunc
	clock *virtualClock

	mu      sync.Mutex
	batches []TestBatchResult
	cursor  Point
	buttons map[MouseButton]State
	keys    map[Key]State
}

func (b *testInputBackend) Close() error                                { return nil }
func (b *testInputBackend) MouseInjection() MouseInjectionBackend       { return MouseInjectionTest }
func (b *testInputBackend) KeyboardInjection() KeyboardInjectionBackend { return KeyboardInjectionTest }
func (b *testInputBackend) InputTag() uintptr                           { return 0 }

func (b *testInputBackend) capabilities() Capabilities {
	return Capabilities{
		RelativeMove: true, AbsoluteMove: true, MouseButtons: true,
		KeyInput: true, UnicodeText: true, CursorPosition: true,
	}
}

func (b *testInputBackend) ScreenSize(context.Context) (Point, error) {
	return Point{}, unsupported("test backend has no screen size")
}

func (b *testInputBackend) MouseSystemSpeed(context.Context) (int, error) {
	return 0, unsupported("test backend has no system mouse speed")
}

func (b *testInputBackend) ListenInput(context.Context, ListenOptions) (*Listener, error) {
	return nil, unsupported("test backend does not listen to input devices")
}

func (b *testInputBackend) CursorPos(ctx context.Context) (Point, error) {
	if err := contextOrBackground(ctx).Err(); err != nil {
		return Point{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cursor, nil
}

func (b *testInputBackend) MouseButtonState(ctx context.Context, button MouseButton) (State, error) {
	if err := contextOrBackground(ctx).Err(); err != nil {
		return Up, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buttons[button], nil
}

func (b *testInputBackend) KeyState(ctx context.Context, key Key) (State, error) {
	if err := contextOrBackground(ctx).Err(); err != nil {
		return Up, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.keys[key], nil
}

func (b *testInputBackend) MoveMouse(ctx context.Context, move MouseMove) error {
	return b.InjectMouse(ctx, []MouseEvent{MouseMoveEvent(move)})
}

func (b *testInputBackend) SetMouseButton(ctx context.Context, button MouseButton, state State) error {
	return b.InjectMouse(ctx, []MouseEvent{MouseButtonEvent(button, state)})
}

func (b *testInputBackend) SetKey(ctx context.Context, key Key, state State) error {
	return b.InjectKeyboard(ctx, []KeyboardEvent{KeyEvent(key, state)})
}

func (b *testInputBackend) InjectMouse(ctx context.Context, events []MouseEvent) error {
	return b.dispatch(ctx, TestBatch{Mouse: events})
}

func (b *testInputBackend) InjectKeyboard(ctx context.Context, events []KeyboardEvent) error {
	return b.dispatch(ctx, TestBatch{Keyboard: events})
}

func (b *testInputBackend) dispatch(ctx context.Context, batch TestBatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	batch = batch.clone()
	confirmed := batch.Len()
	var err error
	if b.send != nil {
		confirmed, err = b.send(ctx, batch.clone())
	}
	if confirmed < 0 || confirmed > batch.Len() {
		err = joinError(fmt.Errorf("makc: test backend confirmed %d of %d events", confirmed, batch.Len()), err)
		confirmed = 0
	} else if err == nil && confirmed < batch.Len() {
		err = io.ErrShortWrite
	}

	b.record(TestBatchResult{Batch: batch, Confirmed: confirmed, Err: err})
	if err != nil {
		// Use this batch's count even when the callback error wraps another batch.
		return &batchError{confirmed: confirmed, err: err}
	}
	return nil
}

func (b *testInputBackend) record(result TestBatchResult) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, event := range result.Batch.Mouse[:min(result.Confirmed, len(result.Batch.Mouse))] {
		switch event.Kind {
		case MouseEventMove:
			if event.Move.Relative {
				b.cursor.X += event.Move.X
				b.cursor.Y += event.Move.Y
			} else {
				b.cursor = Point{X: event.Move.X, Y: event.Move.Y}
			}
		case MouseEventButton:
			b.buttons[event.Button] = event.State
		}
	}
	for _, event := range result.Batch.Keyboard[:min(result.Confirmed, len(result.Batch.Keyboard))] {
		if event.Kind == KeyboardEventKey {
			b.keys[event.Key] = event.State
		}
	}
	b.batches = append(b.batches, result)
}
