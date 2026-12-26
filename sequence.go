package makc

import (
	"context"
	"fmt"
	"time"
)

// InputStepKind describes one step in an InputSequence.
type InputStepKind uint8

const (
	InputStepNone InputStepKind = iota
	InputStepMouse
	InputStepKeyboard
	InputStepPause
)

func (k InputStepKind) String() string {
	switch k {
	case InputStepNone:
		return "noop"
	case InputStepMouse:
		return "mouse"
	case InputStepKeyboard:
		return "keyboard"
	case InputStepPause:
		return "pause"
	default:
		return "unknown"
	}
}

// InputStep is one executable sequence step. Mouse and keyboard steps may
// contain pause events; they are executed by the corresponding device API.
type InputStep struct {
	// Kind selects which payload the step executes.
	Kind InputStepKind

	// Mouse contains events for InputStepMouse.
	Mouse []MouseEvent

	// Keyboard contains events for InputStepKeyboard.
	Keyboard []KeyboardEvent

	// Duration is the delay for InputStepPause.
	Duration time.Duration
}

// InputSequence is an ordered, cancelable list of input steps.
type InputSequence struct {
	// Steps is the ordered list of operations run by Client.Run.
	Steps []InputStep
}

// NewInputSequence creates a sequence from steps.
func NewInputSequence(steps ...InputStep) InputSequence {
	return InputSequence{Steps: cloneInputSteps(steps)}
}

// Append returns a copy of the sequence with steps appended.
func (s InputSequence) Append(steps ...InputStep) InputSequence {
	next := InputSequence{Steps: make([]InputStep, 0, len(s.Steps)+len(steps))}
	next.Steps = append(next.Steps, cloneInputSteps(s.Steps)...)
	next.Steps = append(next.Steps, cloneInputSteps(steps)...)
	return next
}

// WithPause returns a copy of the sequence with a pause step appended.
func (s InputSequence) WithPause(duration time.Duration) InputSequence {
	return s.Append(PauseStep(duration))
}

// MouseStep creates a mouse event step.
func MouseStep(events ...MouseEvent) InputStep {
	return InputStep{
		Kind:  InputStepMouse,
		Mouse: append([]MouseEvent(nil), events...),
	}
}

// KeyboardStep creates a keyboard event step.
func KeyboardStep(events ...KeyboardEvent) InputStep {
	return InputStep{
		Kind:     InputStepKeyboard,
		Keyboard: append([]KeyboardEvent(nil), events...),
	}
}

// PauseStep creates a sequence-level pause step.
func PauseStep(duration time.Duration) InputStep {
	return InputStep{
		Kind:     InputStepPause,
		Duration: duration,
	}
}

// MoveStep creates a mouse movement step.
func MoveStep(move MouseMove) InputStep {
	return MouseStep(MouseMoveEvent(move))
}

// ClickStep creates a mouse click step using a click profile.
func ClickStep(button MouseButton, profile ClickProfile) InputStep {
	return MouseStep(profile.Events(button)...)
}

// DoubleClickStep creates a double-click step with fixed hold and interval
// timing.
func DoubleClickStep(button MouseButton, hold, interval time.Duration) InputStep {
	return ClickStep(button, DoubleClick(hold, interval))
}

// KeyTapStep creates a key tap step with an optional hold pause.
func KeyTapStep(key Key, hold time.Duration) InputStep {
	return KeyboardStep(KeyTapEventsWithHold(key, hold)...)
}

// ComboStep creates a keyboard combo step.
func ComboStep(keys ...Key) InputStep {
	return KeyboardStep(ComboEvents(keys...)...)
}

// TextStep creates a text input step using a typing profile.
func TextStep(text string, profile TypingProfile) InputStep {
	return KeyboardStep(profile.Events(text)...)
}

// SequenceExecutionError identifies the zero-based step that failed or could
// not start because the context was canceled. Err is the original failure.
// ReleaseErr is nil unless releasing held input failed. Both errors can be
// inspected through errors.Is and errors.As.
type SequenceExecutionError struct {
	StepIndex  int
	Err        error
	ReleaseErr error
}

func (e *SequenceExecutionError) Error() string {
	message := fmt.Sprintf("makc: sequence step %d: %v", e.StepIndex, e.Err)
	if e.ReleaseErr != nil {
		message += "\n" + e.ReleaseErr.Error()
	}
	return message
}

func (e *SequenceExecutionError) Unwrap() []error {
	var causes []error
	if e.Err != nil {
		causes = append(causes, e.Err)
	}
	if e.ReleaseErr != nil {
		causes = append(causes, e.ReleaseErr)
	}
	return causes
}

// Run validates the whole sequence before sending any events, then executes it
// with this client. If a step fails, Run attempts to release confirmed presses
// that had a matching release in the sequence and returns a
// *SequenceExecutionError. Validation errors and errors waiting to run are
// returned without that wrapper.
func (c *Client) Run(ctx context.Context, sequence InputSequence) error {
	return c.withInput(ctx, func(ctx context.Context) error {
		return c.runInput(ctx, sequence.Steps)
	})
}

func (c *Client) runInput(ctx context.Context, steps []InputStep) error {
	return c.executeInput(ctx, steps, nil)
}

func (c *Client) executeInput(ctx context.Context, steps []InputStep, trace *executionTrace) error {
	holds := inputHolds{trace: trace}
	switch c.backend.KeyboardInjection() {
	case KeyboardInjectionHID, KeyboardInjectionCGEvent, KeyboardInjectionUInput, KeyboardInjectionXDGPortal:
		holds.physicalKey = leftModifierKey
	}
	if err := validateInputSteps(steps, &holds); err != nil {
		if trace != nil {
			invalid := err.(*SequenceValidationError)
			trace.FailedStep, trace.FailedEvent = invalid.StepIndex, invalid.EventIndex
		}
		return err
	}
	for i, step := range steps {
		if err := c.runInputStep(ctx, step, &holds); err != nil {
			if trace != nil {
				trace.FailedStep = i
			}
			return &SequenceExecutionError{
				StepIndex:  i,
				Err:        err,
				ReleaseErr: holds.release(ctx, c.backend),
			}
		}
		if trace != nil {
			trace.CompletedSteps++
		}
	}
	return nil
}

func (c *Client) runInputStep(ctx context.Context, step InputStep, holds *inputHolds) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch step.Kind {
	case InputStepNone:
		return nil
	case InputStepMouse:
		if len(step.Mouse) == 0 {
			return nil
		}
		return sendBatches(ctx, c, step.Mouse, nil, mousePause, c.backend.InjectMouse,
			func(event MouseEvent) { holds.confirm(mouseControl(event)) }, holds.trace)
	case InputStepKeyboard:
		if len(step.Keyboard) == 0 {
			return nil
		}
		return sendBatches(ctx, c, step.Keyboard, nil, keyboardPause, c.backend.InjectKeyboard,
			func(event KeyboardEvent) { holds.confirm(holds.keyboardControl(event)) }, holds.trace)
	case InputStepPause:
		return c.pauseInput(ctx, step.Duration)
	default:
		return unsupported("unknown input sequence step")
	}
}

// RunSteps executes steps with this client.
func (c *Client) RunSteps(ctx context.Context, steps ...InputStep) error {
	return c.Run(ctx, NewInputSequence(steps...))
}

func cloneInputSteps(steps []InputStep) []InputStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]InputStep, len(steps))
	for i, step := range steps {
		out[i] = step
		out[i].Mouse = append([]MouseEvent(nil), step.Mouse...)
		out[i].Keyboard = append([]KeyboardEvent(nil), step.Keyboard...)
	}
	return out
}
