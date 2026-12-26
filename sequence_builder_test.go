package makc

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"
)

func TestSequenceBuilder(t *testing.T) {
	part := Sequence().MoveBy(5, 6).Click(ButtonLeft).Build()
	b := Sequence().MoveTo(300, 200).Wait(200*time.Millisecond).Type("Hello").Combo(KeyControl, KeyS).Name("save").Repeat(2, part)
	part.Steps[0].Mouse[0].Move.X = 99
	s, err := b.BuildChecked()
	if err != nil || b.StepName(3) != "save" || b.StepName(-1) != "" || len(s.Steps) != 8 {
		t.Fatal(err, s)
	}
	p, err := s.DryRun()
	if err != nil || p.EventCount != 12 || p.PauseDuration != 200*time.Millisecond || len(p.Warnings) != 0 {
		t.Fatal(err, p)
	}
	s.Steps[4].Mouse[0].Move.X = 88
	if s.Steps[6].Mouse[0].Move.X != 5 || b.Build().Steps[4].Mouse[0].Move.X != 5 {
		t.Fatal("shared storage")
	}
	invalid := Sequence().Add(KeyboardStep(KeyDownEvent(KeyUnknown)))
	if _, err := invalid.BuildChecked(); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
}

func TestNestedHoldCancellation(t *testing.T) {
	c, r := NewTestClientWithOptions(WithVirtualTime())
	defer c.Close()
	drag := Sequence().HoldButton(ButtonLeft, Sequence().MoveBy(3, 4).Wait(time.Hour).Build()).Build()
	seq := Sequence().Hold(KeyShift, drag).Build()
	r.CancelAfter(time.Minute)
	report, err := c.RunWithReport(nil, seq)
	if !errors.Is(err, context.Canceled) || report.RecoveryReleases != 2 || len(report.RemainingHolds) != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	batches := r.Batches()
	if len(batches) != 5 || batches[3].Batch.Mouse[0].State != Up || batches[4].Batch.Keyboard[0].State != Up {
		t.Fatal("bad recovery order")
	}
}

func TestBuilderLimitsCannotExecutePrefix(t *testing.T) {
	c, r := NewTestClient(nil)
	defer c.Close()
	body := Sequence().Tap(KeyA).Build()
	for _, b := range []*SequenceBuilder{
		Sequence().Tap(KeyB).Repeat(-1, body),
		Sequence().Tap(KeyB).Repeat(math.MaxInt, body),
		Sequence().Tap(KeyB).Repeat(MaxBuilderSteps, body),
		Sequence().Tap(KeyB).Repeat(1024, NewInputSequence(KeyboardStep(make([]KeyboardEvent, 257)...))),
		Sequence().Tap(KeyB).Repeat(1024, Sequence().Type(string(make([]byte, 16385))).Build()),
	} {
		if _, err := b.BuildChecked(); !errors.Is(err, ErrSequenceLimit) {
			t.Fatal(err)
		}
		if err := c.RunChecked(nil, b.Build()); !errors.Is(err, ErrSequenceLimit) {
			t.Fatal(err)
		}
		if err := c.Run(nil, b.Build()); !errors.Is(err, ErrSequenceLimit) {
			t.Fatal(err)
		}
	}
	if len(r.Batches()) != 0 {
		t.Fatal("sent truncated sequence")
	}
	empty, err := Sequence().Repeat(0, body).Repeat(math.MaxInt, InputSequence{}).BuildChecked()
	if err != nil || len(empty.Steps) != 0 {
		t.Fatal(err)
	}
}

func BenchmarkSequence(b *testing.B) {
	body := Sequence().MoveBy(4, 5).Click(ButtonLeft).Tap(KeyA).Wait(time.Second).Build()
	s := Sequence().Repeat(256, body).Build()
	b.Run("Build1024", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = Sequence().Repeat(256, body).Build()
		}
	})
	b.Run("DryRun1024", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := s.DryRun(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PreflightHID1024", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := s.Preflight(TargetHID); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("VirtualReport", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			c, _ := NewTestClientWithOptions(WithVirtualTime())
			if _, err := c.RunWithReport(context.Background(), body); err != nil {
				b.Fatal(err)
			}
			c.Close()
		}
	})
}
