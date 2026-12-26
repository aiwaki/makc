package makc

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"
)

// SequenceValidationError identifies the first invalid step or event.
// Indices are zero-based. EventIndex is -1 for a step-level error.
type SequenceValidationError struct {
	StepIndex  int
	EventIndex int
	Err        error
}

func (e *SequenceValidationError) Error() string {
	if e.EventIndex < 0 {
		return fmt.Sprintf("makc: sequence step %d: %v", e.StepIndex, e.Err)
	}
	return fmt.Sprintf("makc: sequence step %d, event %d: %v", e.StepIndex, e.EventIndex, e.Err)
}

func (e *SequenceValidationError) Unwrap() error { return e.Err }

// Validate checks the entire sequence without creating a client or consulting
// a backend. Backend-specific checks such as key or coordinate support are
// left to execution. Unpaired presses and releases are valid.
func (s InputSequence) Validate() error {
	return validateInputSteps(s.Steps, nil)
}

func validateInputSteps(steps []InputStep, holds *inputHolds) error {
	for i, step := range steps {
		switch step.Kind {
		case InputStepNone, InputStepPause:
		case InputStepMouse:
			for j, event := range step.Mouse {
				if err := validateMouseEvent(event); err != nil {
					return &SequenceValidationError{StepIndex: i, EventIndex: j, Err: err}
				}
				if holds != nil {
					holds.expect(mouseControl(event))
				}
			}
		case InputStepKeyboard:
			for j, event := range step.Keyboard {
				if err := validateKeyboardEvent(event); err != nil {
					return &SequenceValidationError{StepIndex: i, EventIndex: j, Err: err}
				}
				if holds != nil {
					holds.expect(holds.keyboardControl(event))
				}
			}
		default:
			return &SequenceValidationError{StepIndex: i, EventIndex: -1, Err: invalidStepError(step.Kind)}
		}
	}
	return nil
}

// SequenceRequirement names an operation a backend must support to execute
// a sequence. It does not indicate that a specific backend is available.
type SequenceRequirement string

const (
	SequenceRelativeMove    SequenceRequirement = "relative-move"
	SequenceAbsoluteMove    SequenceRequirement = "absolute-move"
	SequenceMouseButtons    SequenceRequirement = "mouse-buttons"
	SequenceVerticalWheel   SequenceRequirement = "vertical-wheel"
	SequenceHorizontalWheel SequenceRequirement = "horizontal-wheel"
	SequenceKeys            SequenceRequirement = "keys"
	SequenceScanCodes       SequenceRequirement = "scan-codes"
	SequenceUnicodeText     SequenceRequirement = "unicode-text"
)

// SequenceWarningKind describes a nonfatal issue found by DryRun.
type SequenceWarningKind string

const (
	SequenceUnmatchedPress   SequenceWarningKind = "unmatched-press"
	SequenceUnmatchedRelease SequenceWarningKind = "unmatched-release"
)

// SequenceWarning is a press or release without a matching event in the
// sequence. Control is a human-readable key, scan code, or button name.
// Indices are zero-based. The current OS input state is not consulted.
type SequenceWarning struct {
	Kind       SequenceWarningKind
	StepIndex  int
	EventIndex int
	Control    string
}

// SequenceStepPlan summarizes one step. EventCount counts logical input
// events, not native events or pauses.
type SequenceStepPlan struct {
	Kind          InputStepKind
	EventCount    int
	PauseDuration time.Duration
}

// SequencePlan is an offline summary of a valid InputSequence. Requirements
// are listed once each in order of first use. PauseDuration totals positive
// programmed delays (capped at math.MaxInt64 nanoseconds), not execution time.
// Step pause totals use the same cap. Text event contents are not included.
type SequencePlan struct {
	Steps         []SequenceStepPlan
	EventCount    int
	PauseDuration time.Duration
	Requirements  []SequenceRequirement
	Warnings      []SequenceWarning
}

// DryRun validates and summarizes the sequence. It never opens a backend,
// checks permissions, waits for pauses, or sends input. On a validation error
// it returns an empty plan and a *SequenceValidationError.
func (s InputSequence) DryRun() (SequencePlan, error) {
	if err := s.Validate(); err != nil {
		return SequencePlan{}, err
	}
	plan := SequencePlan{Steps: make([]SequenceStepPlan, len(s.Steps))}
	var holds sequencePlanHolds
	for i, step := range s.Steps {
		p := &plan.Steps[i]
		p.Kind = step.Kind
		switch step.Kind {
		case InputStepMouse:
			for j, event := range step.Mouse {
				if event.Kind == MouseEventPause {
					p.PauseDuration = addSequencePause(p.PauseDuration, event.Duration)
					continue
				}
				p.EventCount++
				plan.require(mouseSequenceRequirement(event))
				control, state, ok := mouseControl(event)
				if ok {
					holds.observe(i, j, control, state)
				}
			}
		case InputStepKeyboard:
			for j, event := range step.Keyboard {
				if event.Kind == KeyboardEventPause {
					p.PauseDuration = addSequencePause(p.PauseDuration, event.Duration)
					continue
				}
				p.EventCount++
				plan.require(keyboardSequenceRequirement(event))
				control, state, ok := keyboardControl(event)
				if ok {
					holds.observe(i, j, control, state)
				}
			}
		case InputStepPause:
			p.PauseDuration = max(step.Duration, 0)
		}
		plan.PauseDuration = addSequencePause(plan.PauseDuration, p.PauseDuration)
		plan.EventCount += p.EventCount
	}
	plan.Warnings = holds.warnings()
	return plan, nil
}

func (p *SequencePlan) require(requirement SequenceRequirement) {
	if !slices.Contains(p.Requirements, requirement) {
		p.Requirements = append(p.Requirements, requirement)
	}
}

func addSequencePause(total, pause time.Duration) time.Duration {
	if pause > math.MaxInt64-total {
		return math.MaxInt64
	}
	return total + max(pause, 0)
}

func mouseSequenceRequirement(event MouseEvent) SequenceRequirement {
	switch event.Kind {
	case MouseEventMove:
		if event.Move.Relative {
			return SequenceRelativeMove
		}
		return SequenceAbsoluteMove
	case MouseEventButton:
		return SequenceMouseButtons
	case MouseEventWheel:
		return SequenceVerticalWheel
	default:
		return SequenceHorizontalWheel
	}
}

func keyboardSequenceRequirement(event KeyboardEvent) SequenceRequirement {
	switch event.Kind {
	case KeyboardEventKey:
		return SequenceKeys
	case KeyboardEventScanCode:
		return SequenceScanCodes
	default:
		return SequenceUnicodeText
	}
}

type sequencePlanHolds struct {
	pressed   map[inputControl]SequenceWarning
	unmatched []SequenceWarning
}

func (h *sequencePlanHolds) observe(stepIndex, eventIndex int, control inputControl, state State) {
	_, held := h.pressed[control]
	if state == Up {
		if held {
			delete(h.pressed, control)
		} else {
			h.unmatched = append(h.unmatched, SequenceWarning{SequenceUnmatchedRelease, stepIndex, eventIndex, describeSequenceControl(control)})
		}
	} else if !held {
		if h.pressed == nil {
			h.pressed = make(map[inputControl]SequenceWarning)
		}
		h.pressed[control] = SequenceWarning{Kind: SequenceUnmatchedPress, StepIndex: stepIndex, EventIndex: eventIndex}
	}
}

func (h *sequencePlanHolds) warnings() []SequenceWarning {
	for control, warning := range h.pressed {
		warning.Control = describeSequenceControl(control)
		h.unmatched = append(h.unmatched, warning)
	}
	slices.SortFunc(h.unmatched, func(a, b SequenceWarning) int {
		if n := cmp.Compare(a.StepIndex, b.StepIndex); n != 0 {
			return n
		}
		return cmp.Compare(a.EventIndex, b.EventIndex)
	})
	return h.unmatched
}

func describeSequenceControl(control inputControl) string {
	switch {
	case control.mouse:
		return "mouse button " + control.button.String()
	case control.scan != 0 && control.extended:
		return fmt.Sprintf("extended scan code %#x", control.scan)
	case control.scan != 0:
		return fmt.Sprintf("scan code %#x", control.scan)
	default:
		if name := control.key.String(); name != "unknown" {
			return "key " + name
		}
		return fmt.Sprintf("key %#x", uint16(control.key))
	}
}
