package makc

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func TestPreflightRejectsEntireSequence(t *testing.T) {
	c, l := hidFixture(t)
	ctx := context.Background()
	valid := MoveStep(MouseMove{Relative: true, X: 10})
	s := NewInputSequence(valid, PauseStep(time.Hour),
		KeyboardStep(KeyboardPauseEvent(time.Hour), TextEvent("private"), ScanCodeEvent(1, Up, false)),
		MouseStep(MouseMoveEvent(MouseMove{X: 1}), MouseWheelEvent(1), MouseMoveEvent(MouseMove{Relative: true, Y: math.MinInt16 - 1})),
		InputStep{Kind: 255})
	check := func(r PreflightReport, err error) {
		t.Helper()
		var first *SequenceValidationError
		if !errors.As(err, &first) || !errors.Is(err, ErrHIDRange) || !errors.Is(err, ErrUnsupported) || strings.Contains(err.Error(), "private") || len(r.Issues) != 6 || first != r.Issues[0] {
			t.Fatalf("report: %+v error: %v", r, err)
		}
		for i, p := range [][2]int{{2, 1}, {2, 2}, {3, 0}, {3, 1}, {3, 2}, {4, -1}} {
			if issue := r.Issues[i]; issue.StepIndex != p[0] || issue.EventIndex != p[1] {
				t.Fatalf("issue %d: %v", i, issue)
			}
		}
	}
	check(s.Preflight(TargetHID))
	check(c.Preflight(ctx, s))
	if err := c.RunChecked(ctx, s); !errors.Is(err, ErrHIDRange) || len(l.events) != 0 {
		t.Fatalf("sent %d: %v", len(l.events), err)
	}
	if err := c.RunChecked(ctx, NewInputSequence(valid)); err != nil || len(l.events) != 1 {
		t.Fatalf("valid: %v, %d", err, len(l.events))
	}
}

func TestPreflightTargets(t *testing.T) {
	s := NewInputSequence(MoveStep(MouseMove{}), KeyboardStep(TextEvent("text"), KeyEvent(KeyA, Down), ScanCodeEvent(65535, Down, false), KeyEvent(0xfffe, Down)))
	for target, n := range map[Target]int{TargetWindows: 1, TargetMacOS: 1, TargetLinuxUInput: 4, TargetLinuxX11: 3, TargetLinuxPortal: 3, TargetLinuxPortalMonitor: 2, TargetHID: 4, TargetTest: 0} {
		r, err := s.Preflight(target)
		if len(r.Issues) != n || (err == nil) != (n == 0) {
			t.Errorf("%s: %v (want %d)", target, err, n)
		}
	}
	if _, err := s.Preflight(""); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	c, rec := NewTestClient(nil)
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.RunChecked(ctx, s); !errors.Is(err, context.Canceled) || len(rec.Batches()) != 0 {
		t.Fatal(err)
	}
	if _, err := c.Preflight(ctx, s); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
