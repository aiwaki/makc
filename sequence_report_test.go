package makc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

type mappedKeyboard struct {
	*testInputBackend
	kind KeyboardInjectionBackend
}

func (b mappedKeyboard) KeyboardInjection() KeyboardInjectionBackend { return b.kind }

func TestMappedModifierRecovery(t *testing.T) {
	for _, kind := range []KeyboardInjectionBackend{KeyboardInjectionCGEvent, KeyboardInjectionUInput, KeyboardInjectionXDGPortal} {
		b := &testInputBackend{keys: make(map[Key]State)}
		c := newClient(mappedKeyboard{b, kind})
		for key, left := range map[Key]Key{KeyControl: KeyLeftControl, KeyShift: KeyLeftShift, KeyAlt: KeyLeftAlt} {
			b.send = func(_ context.Context, batch TestBatch) (int, error) {
				if batch.Len() == 2 {
					return 1, io.ErrShortWrite
				}
				return batch.Len(), nil
			}
			s := NewInputSequence(KeyboardStep(KeyDownEvent(key), KeyUpEvent(left)))
			r, err := c.RunWithReport(nil, s)
			if !errors.Is(err, io.ErrShortWrite) || r.RecoveryReleases != 1 || len(r.RemainingHolds) != 0 {
				t.Fatalf("%v %v: %+v %v", kind, key, r, err)
			}
			release := b.batches[len(b.batches)-1].Batch.Keyboard
			if len(release) != 1 || release[0] != KeyUpEvent(left) {
				t.Fatalf("%v: expected release of %v, got %+v", kind, left, release)
			}
		}
		c.Close()
	}
}

func TestReportPartialAndRecovery(t *testing.T) {
	for _, failed := range []bool{false, true} {
		cleanup := errors.New("cleanup")
		n := 0
		client, rec := NewTestClientWithOptions(WithVirtualTime(), WithTestSend(func(ctx context.Context, b TestBatch) (int, error) {
			n++
			if n == 3 {
				return 1, nil
			}
			if n == 4 && failed {
				return 0, cleanup
			}
			return b.Len(), nil
		}))
		seq := NewInputSequence(KeyboardStep(TextEvent("private"), KeyDownEvent(KeyShift)),
			MouseStep(MouseMoveEvent(Rel(1, 2)), MousePauseEvent(time.Minute), MouseButtonEvent(ButtonLeft, Down), MouseButtonEvent(ButtonLeft, Up)),
			KeyboardStep(KeyUpEvent(KeyShift)), PauseStep(time.Hour))
		r, err := client.RunWithReport(nil, seq)
		var failure *SequenceExecutionError
		if !errors.As(err, &failure) || !errors.Is(err, io.ErrShortWrite) || errors.Is(failure.ReleaseErr, cleanup) != failed || errors.Is(err, cleanup) != failed {
			t.Fatal(err)
		}
		if r.FailedStep != 1 || r.FailedEvent != 3 || r.CompletedSteps != 1 || r.ConfirmedEvents != 4 || r.DeliveryUncertain || r.RecoveryAttempts != 2 || r.RecoveryReleases != 2-len(r.RemainingHolds) || (len(r.RemainingHolds) > 0) != failed || r.PlannedPause != time.Hour+time.Minute || r.VirtualElapsed != time.Minute || strings.Contains(fmt.Sprint(r), "private") {
			t.Fatalf("report: %+v", r)
		}
		if failed && !strings.Contains(r.RemainingHolds[0], "mouse button") {
			t.Fatal(r)
		}
		if rec.VirtualTime() != time.Minute || len(rec.Batches()) != 5 {
			t.Fatal("unexpected virtual time or recovery count")
		}
		client.Close()
	}
}

func TestVirtualTimeCancellation(t *testing.T) {
	c, r := NewTestClientWithOptions(WithVirtualTime())
	defer c.Close()
	seq := NewInputSequence(PauseStep(time.Second), KeyboardStep(KeyDownEvent(KeyA), KeyboardPauseEvent(time.Hour), KeyUpEvent(KeyA)))
	r.CancelAfter(time.Second + time.Millisecond)
	report, err := c.RunWithReport(nil, seq)
	if !errors.Is(err, context.Canceled) || report.FailedStep != 1 || report.FailedEvent != 1 || report.RecoveryReleases != 1 || report.ConfirmedEvents != 1 || len(report.RemainingHolds) != 0 || report.VirtualElapsed != time.Second+time.Millisecond {
		t.Fatalf("%+v %v", report, err)
	}
	r.TimeoutAfter(time.Second)
	report, err = c.RunWithReport(nil, seq)
	if !errors.Is(err, context.DeadlineExceeded) || report.FailedStep != 0 || report.FailedEvent != -1 || report.VirtualElapsed != time.Second || report.ConfirmedEvents != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	r.CancelAfter(0)
	if err := c.Run(nil, seq); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	report, err = c.RunWithReport(nil, seq)
	if err != nil || report.CompletedSteps != 2 || report.ConfirmedEvents != 2 || report.FailedStep != -1 || report.FailedEvent != -1 || report.PlannedPause != report.VirtualElapsed || r.VirtualTime() != time.Hour+3*time.Second+time.Millisecond {
		t.Fatalf("%+v %v", report, err)
	}
	if err := c.Run(nil, NewInputSequence(PauseStep(math.MaxInt64))); err != nil || r.VirtualTime() != math.MaxInt64 {
		t.Fatal(r.VirtualTime(), err)
	}
	plain, plainRecorder := NewTestClient(nil)
	defer plain.Close()
	if plainRecorder.CancelAfter(0) || plainRecorder.TimeoutAfter(0) || plainRecorder.VirtualTime() != 0 {
		t.Fatal("default clock is real")
	}
}

func TestReportHIDLossAndValidation(t *testing.T) {
	c, l := hidFixture(t)
	l.send = func(_ context.Context, i int) (bool, error) {
		if i == 0 {
			return true, io.ErrUnexpectedEOF
		}
		return false, nil
	}
	r, err := c.RunWithReport(nil, NewInputSequence(KeyTapStep(KeyA, 0)))
	if !errors.Is(err, io.ErrUnexpectedEOF) || !r.DeliveryUncertain || r.ConfirmedEvents != 0 || r.FailedEvent != 0 || r.RecoveryReleases != 1 || len(r.RemainingHolds) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = c.RunWithReport(nil, NewInputSequence(MouseStep(MouseMoveEvent(Rel(1, 2)), MouseMoveEvent(Abs(1, 2)))))
	if err == nil || r.FailedEvent != 1 || r.ConfirmedEvents != 0 || r.DeliveryUncertain || len(l.events) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = c.RunWithReport(nil, NewInputSequence(KeyTapStep(KeyA, 0), KeyboardStep(KeyDownEvent(KeyUnknown))))
	if err == nil || r.FailedStep != 1 || r.FailedEvent != 0 || r.CompletedSteps != 0 || len(l.events) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestReportUnpairedAndFullPrefix(t *testing.T) {
	c, _ := NewTestClient(func(_ context.Context, b TestBatch) (int, error) { return b.Len(), io.ErrClosedPipe })
	defer c.Close()
	r, err := c.RunWithReport(nil, NewInputSequence(KeyboardStep(KeyDownEvent(KeyA), KeyDownEvent(KeyB)), KeyboardStep(KeyUpEvent(KeyB))))
	if !errors.Is(err, io.ErrClosedPipe) || r.FailedEvent != -1 || r.ConfirmedEvents != 2 || r.RecoveryReleases != 1 || len(r.RemainingHolds) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestConcurrentReportsAreIsolated(t *testing.T) {
	c, rec := NewTestClientWithOptions(WithVirtualTime())
	defer c.Close()
	var wg sync.WaitGroup
	for i := 1; i <= 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := time.Duration(i) * time.Minute
			r, err := c.RunWithReport(nil, NewInputSequence(PauseStep(d), KeyTapStep(KeyA, 0)))
			if err != nil || r.VirtualElapsed != d || r.ConfirmedEvents != 2 || rec.VirtualTime() < d {
				t.Errorf("%+v %v", r, err)
			}
		}()
	}
	wg.Wait()
	if rec.VirtualTime() != 136*time.Minute {
		t.Fatal(rec.VirtualTime())
	}
}
