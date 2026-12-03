package makc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc"
)

func headlessPairedSequence() makc.InputSequence {
	return makc.NewInputSequence(
		makc.MouseStep(makc.MouseButtonEvent(makc.ButtonLeft, makc.Down)),
		makc.KeyboardStep(makc.KeyDownEvent(makc.KeyA), makc.KeyDownEvent(makc.KeyB)),
		makc.KeyboardStep(makc.KeyUpEvent(makc.KeyB), makc.KeyUpEvent(makc.KeyA)),
		makc.MouseStep(makc.MouseButtonEvent(makc.ButtonLeft, makc.Up)),
	)
}

func assertHeadlessRelease(t *testing.T, recorder *makc.TestRecorder, err, cause error) {
	t.Helper()
	var stepErr *makc.SequenceExecutionError
	if !errors.As(err, &stepErr) || stepErr.StepIndex != 1 || !errors.Is(err, cause) || stepErr.ReleaseErr != nil {
		t.Fatalf("got %v, want failure at step 1 with successful cleanup", err)
	}
	want := []makc.TestBatchResult{
		{Batch: makc.TestBatch{Mouse: []makc.MouseEvent{makc.MouseButtonEvent(makc.ButtonLeft, makc.Down)}}, Confirmed: 1},
		{Batch: makc.TestBatch{Keyboard: []makc.KeyboardEvent{makc.KeyDownEvent(makc.KeyA), makc.KeyDownEvent(makc.KeyB)}}, Confirmed: 1, Err: cause},
		{Batch: makc.TestBatch{Keyboard: []makc.KeyboardEvent{makc.KeyUpEvent(makc.KeyA)}}, Confirmed: 1},
		{Batch: makc.TestBatch{Mouse: []makc.MouseEvent{makc.MouseButtonEvent(makc.ButtonLeft, makc.Up)}}, Confirmed: 1},
	}
	if got := recorder.Batches(); !reflect.DeepEqual(got, want) {
		t.Fatalf("batches = %+v, want %+v", got, want)
	}
}

func assertHeadlessControlsUp(t *testing.T, client *makc.Client) {
	t.Helper()
	ctx := context.Background()
	for _, key := range []makc.Key{makc.KeyA, makc.KeyB} {
		if down, err := client.Keyboard.Down(ctx, key); err != nil || down {
			t.Errorf("keyboard %v down = %t, %v; want false, nil", key, down, err)
		}
	}
	if down, err := client.Mouse.Down(ctx, makc.ButtonLeft); err != nil || down {
		t.Errorf("mouse button down = %t, %v; want false, nil", down, err)
	}
}

func TestHeadlessClientPartialSendReleasesAcceptedControls(t *testing.T) {
	cause := errors.New("test send failed")
	client, recorder := makc.NewTestClient(func(_ context.Context, batch makc.TestBatch) (int, error) {
		if len(batch.Keyboard) == 2 {
			return 1, cause
		}
		return batch.Len(), nil
	})
	t.Cleanup(func() { _ = client.Close() })
	err := client.Run(context.Background(), headlessPairedSequence())
	assertHeadlessRelease(t, recorder, err, cause)
	assertHeadlessControlsUp(t, client)
}

func TestHeadlessClientCancellationReleasesAcceptedControls(t *testing.T) {
	for _, closeClient := range []bool{false, true} {
		name := "cancel operation"
		if closeClient {
			name = "close client"
		}
		t.Run(name, func(t *testing.T) {
			limit, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			ctx, cancel := context.WithCancel(limit)
			defer cancel()
			started := make(chan struct{})
			client, recorder := makc.NewTestClient(func(sendCtx context.Context, batch makc.TestBatch) (int, error) {
				if len(batch.Keyboard) == 2 {
					close(started)
					<-sendCtx.Done()
					return 1, sendCtx.Err()
				}
				if err := sendCtx.Err(); err != nil {
					return 0, err
				}
				return batch.Len(), nil
			})
			t.Cleanup(func() { _ = client.Close() })
			result := make(chan error, 1)
			go func() { result <- client.Run(ctx, headlessPairedSequence()) }()
			select {
			case <-started:
			case <-limit.Done():
				t.Fatal("keyboard batch did not start")
			}
			if closeClient {
				closed := make(chan error, 1)
				go func() { closed <- client.Close() }()
				select {
				case err := <-closed:
					if err != nil {
						t.Fatal(err)
					}
				case <-limit.Done():
					t.Fatal("client did not close")
				}
			} else {
				cancel()
			}
			select {
			case err := <-result:
				assertHeadlessRelease(t, recorder, err, context.Canceled)
			case <-limit.Done():
				t.Fatal("canceled sequence did not finish")
			}
			if !closeClient {
				assertHeadlessControlsUp(t, client)
			}
		})
	}
}

func TestHeadlessClientReportsUnsuccessfulRelease(t *testing.T) {
	sendErr := errors.New("test button send failed")
	releaseErr := errors.New("test button release failed")
	client, recorder := makc.NewTestClient(func(_ context.Context, batch makc.TestBatch) (int, error) {
		if len(batch.Mouse) == 2 {
			return 1, sendErr
		}
		return 0, releaseErr
	})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	err := client.Mouse.Click(ctx, makc.ButtonLeft)
	var stepErr *makc.SequenceExecutionError
	if !errors.As(err, &stepErr) || !errors.Is(stepErr.Err, sendErr) || !errors.Is(stepErr.ReleaseErr, releaseErr) {
		t.Fatalf("expected separate send and release failures, got %v", err)
	}
	batches := recorder.Batches()
	if len(batches) != 2 || batches[0].Confirmed != 1 || batches[1].Confirmed != 0 || !errors.Is(batches[1].Err, releaseErr) {
		t.Fatalf("unexpected batches: %+v", batches)
	}
	if down, err := client.Mouse.Down(ctx, makc.ButtonLeft); err != nil || !down {
		t.Fatalf("button state = %t, %v; a failed release must not change it", down, err)
	}
}

func TestHeadlessClientShortWriteReleasesScanCode(t *testing.T) {
	client, recorder := makc.NewTestClient(func(_ context.Context, batch makc.TestBatch) (int, error) {
		return 1, nil
	})
	t.Cleanup(func() { _ = client.Close() })
	err := client.Keyboard.ScanTap(context.Background(), 29, true)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("ScanTap returned %v, want io.ErrShortWrite", err)
	}
	batches := recorder.Batches()
	if len(batches) != 2 || batches[1].Confirmed != 1 ||
		!reflect.DeepEqual(batches[1].Batch.Keyboard, []makc.KeyboardEvent{makc.ScanCodeEvent(29, makc.Up, true)}) {
		t.Fatalf("unexpected cleanup batches: %+v", batches)
	}
}

func TestHeadlessClientRejectsInvalidConfirmedCounts(t *testing.T) {
	for _, count := range []int{-1, 2} {
		cause := errors.New("scripted failure")
		client, recorder := makc.NewTestClient(func(context.Context, makc.TestBatch) (int, error) {
			return count, cause
		})
		ctx := context.Background()
		err := client.Keyboard.Press(ctx, makc.KeyA)
		if !errors.Is(err, cause) || !strings.Contains(err.Error(), "confirmed") {
			t.Errorf("Press with count %d returned %v, want an invalid count error wrapping %v", count, err, cause)
		}
		if batches := recorder.Batches(); len(batches) != 1 || batches[0].Confirmed != 0 {
			t.Errorf("invalid counts must accept no events: %+v", batches)
		}
		assertHeadlessControlsUp(t, client)
		if err := client.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHeadlessClientSnapshotsDoNotShareEventSlices(t *testing.T) {
	var recorder *makc.TestRecorder
	client, recorder := makc.NewTestClient(func(_ context.Context, batch makc.TestBatch) (int, error) {
		if len(recorder.Batches()) != 0 {
			t.Error("an in-flight batch should not be recorded yet")
		}
		batch.Keyboard[0] = makc.KeyDownEvent(makc.KeyB)
		return batch.Len(), nil
	})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	if err := client.Keyboard.Press(ctx, makc.KeyA); err != nil {
		t.Fatal(err)
	}
	snapshot := recorder.Batches()
	if len(snapshot) != 1 || !reflect.DeepEqual(snapshot[0].Batch.Keyboard, []makc.KeyboardEvent{makc.KeyDownEvent(makc.KeyA)}) {
		t.Fatalf("callback changed the recorded attempt: %+v", snapshot)
	}
	snapshot[0].Batch.Keyboard[0] = makc.KeyDownEvent(makc.KeyC)
	snapshot[0].Confirmed = 0
	if got := recorder.Batches()[0]; got.Confirmed != 1 || got.Batch.Keyboard[0] != makc.KeyDownEvent(makc.KeyA) {
		t.Fatalf("mutating a snapshot changed the recorder: %+v", got)
	}
	if down, err := client.Keyboard.Down(ctx, makc.KeyA); err != nil || !down {
		t.Fatalf("confirmed key A was not applied: %t, %v", down, err)
	}
}

func TestHeadlessClientDoesNotUseDesktopCapabilities(t *testing.T) {
	client, recorder := makc.NewTestClient(nil)
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	caps, err := client.Capabilities(ctx)
	if err != nil || caps.MouseBackend != makc.MouseInjectionTest || caps.KeyboardBackend != makc.KeyboardInjectionTest ||
		!caps.CursorPosition || caps.ScreenSize || caps.PointerSpeed || len(caps.ListenBackends) != 0 {
		t.Fatalf("Capabilities = %+v, %v", caps, err)
	}
	if _, err := client.Listen(ctx, makc.ListenOptions{}); !errors.Is(err, makc.ErrUnsupported) {
		t.Fatalf("Listen returned %v, want ErrUnsupported", err)
	}
	if _, err := client.Mouse.ScreenSize(ctx); !errors.Is(err, makc.ErrUnsupported) {
		t.Fatalf("ScreenSize returned %v, want ErrUnsupported", err)
	}
	if err := client.Mouse.MoveTo(ctx, 10, 20); err != nil {
		t.Fatal(err)
	}
	if err := client.Mouse.MoveBy(ctx, 2, -3); err != nil {
		t.Fatal(err)
	}
	if got, err := client.Mouse.Position(ctx); err != nil || got != (makc.Point{X: 12, Y: 17}) {
		t.Fatalf("simulated position = %+v, %v", got, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Mouse.MoveTo(ctx, 0, 0); !errors.Is(err, makc.ErrClosed) {
		t.Fatalf("MoveTo after close returned %v", err)
	}
	if len(recorder.Batches()) != 2 {
		t.Fatal("closing a client should preserve the recorded attempts")
	}
	for _, opt := range []makc.Option{
		makc.WithMouseInjection(makc.MouseInjectionTest),
		makc.WithKeyboardInjection(makc.KeyboardInjectionTest),
	} {
		if c, err := makc.OpenContext(ctx, opt); c != nil || !errors.Is(err, makc.ErrUnsupported) {
			t.Fatalf("OpenContext with a test backend returned %v, %v", c, err)
		}
	}
}

func ExampleNewTestClient() {
	client, recorder := makc.NewTestClient(func(_ context.Context, batch makc.TestBatch) (int, error) {
		if batch.Len() == 2 {
			return 1, io.ErrShortWrite
		}
		return batch.Len(), nil
	})
	defer client.Close()

	err := client.Keyboard.Tap(context.Background(), makc.KeyA)
	batches := recorder.Batches()
	fmt.Println(errors.Is(err, io.ErrShortWrite))
	fmt.Println(batches[0].Confirmed, batches[1].Batch.Keyboard[0].State)
	// Output:
	// true
	// 1 up
}
