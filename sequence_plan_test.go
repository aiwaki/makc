package makc

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestSequenceDryRunSummarizesLogicalEventsAndRequirements(t *testing.T) {
	sequence := NewInputSequence(
		MouseStep(MouseMoveEvent(Rel(1, 0)), MouseMoveEvent(Abs(50, 20)),
			MouseButtonEvent(ButtonLeft, Down), MouseWheelEvent(WheelDelta), MousePauseEvent(20*time.Millisecond)),
		PauseStep(50*time.Millisecond),
		KeyboardStep(KeyDownEvent(KeyA), KeyUpEvent(KeyA), ScanCodeEvent(30, Down, false),
			KeyboardPauseEvent(30*time.Millisecond), TextEvent("example text")),
		MouseStep(MouseButtonEvent(ButtonLeft, Up), MouseHWheelEvent(-WheelDelta), MouseMoveEvent(Rel(2, 0))),
		KeyboardStep(ScanCodeEvent(30, Up, false)),
		InputStep{},
	)
	plan, err := sequence.DryRun()
	if err != nil {
		t.Fatal(err)
	}
	wantSteps := []SequenceStepPlan{
		{InputStepMouse, 4, 20 * time.Millisecond},
		{InputStepPause, 0, 50 * time.Millisecond},
		{InputStepKeyboard, 4, 30 * time.Millisecond},
		{InputStepMouse, 3, 0},
		{InputStepKeyboard, 1, 0},
		{InputStepNone, 0, 0},
	}
	wantRequirements := []SequenceRequirement{
		SequenceRelativeMove, SequenceAbsoluteMove, SequenceMouseButtons, SequenceVerticalWheel,
		SequenceKeys, SequenceScanCodes, SequenceUnicodeText, SequenceHorizontalWheel,
	}
	if !reflect.DeepEqual(plan.Steps, wantSteps) || !reflect.DeepEqual(plan.Requirements, wantRequirements) {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if plan.EventCount != 12 || plan.PauseDuration != 100*time.Millisecond || len(plan.Warnings) != 0 {
		t.Fatalf("unexpected totals or warnings: %+v", plan)
	}
}

func TestDryRunWarnsAboutUnpairedControlsInSequenceOrder(t *testing.T) {
	seq := NewInputSequence(
		KeyboardStep(KeyDownEvent(KeyA), KeyDownEvent(KeyB), KeyDownEvent(KeyB)),
		MouseStep(MouseButtonEvent(ButtonRight, Up), MouseButtonEvent(ButtonLeft, Down)),
		KeyboardStep(KeyUpEvent(KeyA), ScanCodeEvent(29, Down, false), ScanCodeEvent(29, Up, true)),
		MouseStep(MouseButtonEvent(ButtonLeft, Up)),
	)
	if err := seq.Validate(); err != nil {
		t.Fatalf("unpaired manual holds should be valid: %v", err)
	}
	plan, err := seq.DryRun()
	if err != nil {
		t.Fatal(err)
	}
	want := []SequenceWarning{
		{SequenceUnmatchedPress, 0, 1, "key b"},
		{SequenceUnmatchedRelease, 1, 0, "mouse button right"},
		{SequenceUnmatchedPress, 2, 1, "scan code 0x1d"},
		{SequenceUnmatchedRelease, 2, 2, "extended scan code 0x1d"},
	}
	if !reflect.DeepEqual(plan.Warnings, want) {
		t.Fatalf("warnings = %+v, want %+v", plan.Warnings, want)
	}
}

func TestDryRunDoesNotWaitForPausesOrOverflowTotals(t *testing.T) {
	seq := NewInputSequence(
		MouseStep(MousePauseEvent(-time.Second), MousePauseEvent(math.MaxInt64), MousePauseEvent(time.Second)),
		PauseStep(-time.Second),
		PauseStep(time.Hour),
	)
	plan, err := seq.DryRun()
	if err != nil {
		t.Fatal(err)
	}
	if plan.PauseDuration != math.MaxInt64 || plan.Steps[0].PauseDuration != math.MaxInt64 || plan.Steps[1].PauseDuration != 0 || plan.EventCount != 0 {
		t.Fatalf("unexpected plan for pauses: %+v", plan)
	}
}

func TestValidationAndRunRejectInvalidStepBeforeAnyInput(t *testing.T) {
	for _, tt := range []struct {
		name       string
		step       InputStep
		eventIndex int
	}{
		{"unknown step", InputStep{Kind: 99}, -1},
		{"unknown mouse event", MouseStep(MouseMoveEvent(Rel(1, 0)), MouseEvent{Kind: 99}), 1},
		{"unknown button", MouseStep(MouseButtonEvent(MouseButton(99), Down)), 0},
		{"invalid button state", MouseStep(MouseButtonEvent(ButtonLeft, State(99))), 0},
		{"unknown keyboard event", KeyboardStep(KeyboardEvent{Kind: 99}), 0},
		{"unknown key", KeyboardStep(KeyDownEvent(KeyUnknown)), 0},
		{"invalid key state", KeyboardStep(KeyEvent(KeyA, State(99))), 0},
		{"zero scan code", KeyboardStep(ScanCodeEvent(0, Down, false)), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			seq := NewInputSequence(MoveStep(Rel(1, 2)), tt.step)
			check := func(err error) {
				t.Helper()
				var invalid *SequenceValidationError
				if !errors.As(err, &invalid) || !errors.Is(err, ErrUnsupported) || invalid.StepIndex != 1 || invalid.EventIndex != tt.eventIndex {
					t.Fatalf("got %v, want step 1 and event %d", err, tt.eventIndex)
				}
			}
			check(seq.Validate())
			plan, err := seq.DryRun()
			check(err)
			if !reflect.DeepEqual(plan, SequencePlan{}) {
				t.Fatalf("DryRun returned a partial plan: %+v", plan)
			}
			b := &sequenceTestBackend{}
			c := newSequenceTestClient(b)
			check(c.Run(context.Background(), seq))
			if len(b.order) != 0 {
				t.Fatalf("Run sent input before validating the full sequence: %v", b.order)
			}
		})
	}
}
