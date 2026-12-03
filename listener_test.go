package makc

import (
	"context"
	"errors"
	"testing"
	"time"
)

type lifecycleListenBackend struct {
	sequenceTestBackend
	listen func(context.Context) (*Listener, error)
	close  func() error
}

func (b *lifecycleListenBackend) ListenInput(ctx context.Context, _ ListenOptions) (*Listener, error) {
	return b.listen(ctx)
}

func (b *lifecycleListenBackend) Close() error { return b.close() }

func TestCloseStopsListenerAndClosesEvents(t *testing.T) {
	events := make(chan InputEvent)
	stopped := make(chan struct{})
	b := &lifecycleListenBackend{
		listen: func(ctx context.Context) (*Listener, error) {
			ctx, cancel := context.WithCancel(ctx)
			done := startListenerJob(func(result chan<- error) {
				defer close(stopped)
				defer close(events)
				<-ctx.Done()
				result <- nil
			})
			return newListener(events, done, cancel, nil), nil
		},
		close: func() error {
			select {
			case <-stopped:
				return nil
			default:
				return errors.New("backend closed before listener cleanup")
			}
		},
	}
	c := managedTestClient(b)
	l, err := c.Listen(context.Background(), ListenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- c.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked")
	}
	if _, ok := <-l.Events; ok {
		t.Fatal("Events is still open")
	}
	for range 2 {
		if err := l.Wait(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCloseCancelsListenerStartup(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	b := &lifecycleListenBackend{
		listen: func(ctx context.Context) (*Listener, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return nil, ctx.Err()
		},
		close: func() error {
			select {
			case <-stopped:
				return nil
			default:
				return errors.New("backend closed during listener startup")
			}
		},
	}
	c := managedTestClient(b)
	listenDone := make(chan error, 1)
	go func() {
		_, err := c.Listen(context.Background(), ListenOptions{})
		listenDone <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Listen did not start")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- c.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked during listener startup")
	}
	if err := <-listenDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("Listen returned %v", err)
	}
}

func TestNormalizeListenOptions(t *testing.T) {
	opts := normalizeListenOptions(ListenOptions{})
	if opts.Mask != ListenAll {
		t.Fatalf("Mask = %d, want ListenAll", opts.Mask)
	}
	if opts.Buffer != 64 {
		t.Fatalf("Buffer = %d, want 64", opts.Buffer)
	}

	opts = normalizeListenOptions(ListenOptions{
		Mask:   ListenMouse,
		Buffer: 1,
	})
	if opts.Mask != ListenMouse {
		t.Fatalf("Mask = %d, want ListenMouse", opts.Mask)
	}
	if opts.Buffer != 1 {
		t.Fatalf("Buffer = %d, want 1", opts.Buffer)
	}
}

func TestValidateListenOptionsRejectsUnknownMask(t *testing.T) {
	err := validateListenOptions(ListenOptions{Mask: ListenMask(1 << 7)})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("validateListenOptions() error = %v, want ErrUnsupported", err)
	}
}

func TestClientListenUsesBackgroundForNilContext(t *testing.T) {
	backend := &listenTestBackend{}
	client := &Client{backend: backend}

	//lint:ignore SA1012 Listen intentionally accepts nil contexts for API consistency.
	_, err := client.Listen(nil, ListenOptions{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Listen() error = %v, want ErrUnsupported", err)
	}
	if backend.ctx == nil {
		t.Fatal("ListenInput context is nil, want background context")
	}
}

func TestClientListenRejectsUnknownMaskBeforeBackend(t *testing.T) {
	backend := &listenTestBackend{}
	client := &Client{backend: backend}

	_, err := client.Listen(context.Background(), ListenOptions{Mask: ListenMask(1 << 7)})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Listen() error = %v, want ErrUnsupported", err)
	}
	if backend.called {
		t.Fatal("ListenInput was called for an invalid mask")
	}
}

func TestListenBackendString(t *testing.T) {
	tests := map[ListenBackend]string{
		ListenBackendAuto:         "auto",
		ListenBackendLowLevelHook: "hook",
		ListenBackendRawInput:     "rawinput",
		ListenBackendEvdev:        "evdev",
		ListenBackend(0xFF):       "unknown",
	}
	for backend, want := range tests {
		if got := backend.String(); got != want {
			t.Fatalf("ListenBackend(%d).String() = %q, want %q", backend, got, want)
		}
	}
}

type listenTestBackend struct {
	sequenceTestBackend
	called bool
	ctx    context.Context
}

func (b *listenTestBackend) ListenInput(ctx context.Context, _ ListenOptions) (*Listener, error) {
	b.called = true
	b.ctx = ctx
	return nil, ErrUnsupported
}

func TestPrepareInputEventFiltersInjectedByDefault(t *testing.T) {
	event := InputEvent{Injected: true}
	if prepareInputEvent(&event, ListenOptions{}) {
		t.Fatal("expected injected event to be filtered")
	}
}

func TestPrepareInputEventIncludesInjected(t *testing.T) {
	event := InputEvent{Injected: true}
	if !prepareInputEvent(&event, ListenOptions{IncludeInjected: true}) {
		t.Fatal("expected injected event to be included")
	}
	if !event.Injected {
		t.Fatal("expected injected marker to be preserved")
	}
}

func TestPrepareInputEventNormalizesOwnInjected(t *testing.T) {
	event := InputEvent{
		Injected:               true,
		LowerIntegrityInjected: true,
		Own:                    true,
	}
	if !prepareInputEvent(&event, ListenOptions{NormalizeOwnInjected: true}) {
		t.Fatal("expected own normalized event to be included")
	}
	if event.Injected || event.LowerIntegrityInjected {
		t.Fatalf("expected injected markers to be normalized: %+v", event)
	}
}

func TestMarkOwnInputEvent(t *testing.T) {
	event := InputEvent{ExtraInfo: 0xCAFE}
	markOwnInputEvent(&event, 0xCAFE)
	if !event.Own {
		t.Fatal("expected matching tag to mark event as own")
	}

	event = InputEvent{ExtraInfo: 0xCAFE}
	markOwnInputEvent(&event, 0)
	if event.Own {
		t.Fatal("expected zero tag not to mark event as own")
	}
}
