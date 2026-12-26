package makc

import (
	"errors"
	"slices"
	"time"
)

// Builder limits apply to the expanded sequence, not to manually
// constructed InputSequence values or to individual backend calls.
const (
	MaxBuilderSteps     = 65536
	MaxBuilderEvents    = 262144
	MaxBuilderTextBytes = 16 << 20
)

// ErrSequenceLimit indicates a negative repeat count or excessive expansion.
var ErrSequenceLimit = errors.New("makc: invalid repeat count or sequence builder limit exceeded")

// SequenceBuilder is a mutable, single-writer builder. The zero value is
// ready for use. Each Build returns a new independent InputSequence.
type SequenceBuilder struct {
	steps             []InputStep
	events, textBytes int
	names             map[int]string
	err               error
}

// Sequence starts an empty sequence.
func Sequence() *SequenceBuilder { return &SequenceBuilder{} }

// MoveTo adds an absolute move.
func (b *SequenceBuilder) MoveTo(x, y int) *SequenceBuilder { return b.Add(MoveStep(Abs(x, y))) }

// MoveBy adds a relative move.
func (b *SequenceBuilder) MoveBy(x, y int) *SequenceBuilder { return b.Add(MoveStep(Rel(x, y))) }

// Click adds a press and release of button.
func (b *SequenceBuilder) Click(button MouseButton) *SequenceBuilder {
	return b.Add(ClickStep(button, ClickProfile{}))
}

// Wait adds a programmed pause, following PauseStep semantics.
func (b *SequenceBuilder) Wait(d time.Duration) *SequenceBuilder { return b.Add(PauseStep(d)) }

// Type adds one logical Unicode text event.
func (b *SequenceBuilder) Type(text string) *SequenceBuilder {
	return b.Add(KeyboardStep(TextEvent(text)))
}

// Tap adds a key press and release.
func (b *SequenceBuilder) Tap(key Key) *SequenceBuilder { return b.Add(KeyTapStep(key, 0)) }

// Combo adds a chord with reverse-order releases.
func (b *SequenceBuilder) Combo(keys ...Key) *SequenceBuilder {
	if len(keys) > (MaxBuilderEvents-b.events)/2 {
		b.err = ErrSequenceLimit
		return b
	}
	return b.Add(ComboStep(keys...))
}

// Hold surrounds body with a key press and its matching release. The body
// should not operate on that same control.
func (b *SequenceBuilder) Hold(key Key, body InputSequence) *SequenceBuilder {
	return b.Add(KeyboardStep(KeyDownEvent(key))).Include(body).Add(KeyboardStep(KeyUpEvent(key)))
}

// HoldButton is the mouse equivalent of Hold.
func (b *SequenceBuilder) HoldButton(button MouseButton, body InputSequence) *SequenceBuilder {
	return b.Add(MouseStep(MouseButtonEvent(button, Down))).Include(body).Add(MouseStep(MouseButtonEvent(button, Up)))
}

// Add appends copies of existing steps.
func (b *SequenceBuilder) Add(steps ...InputStep) *SequenceBuilder {
	return b.Include(InputSequence{Steps: steps})
}

// Include appends a copy of a reusable sequence.
func (b *SequenceBuilder) Include(s InputSequence) *SequenceBuilder { return b.Repeat(1, s) }

// Repeat appends n copies. Expansion is checked before any allocation or
// multiplication. Zero repeats and repeating an empty sequence are no-ops.
func (b *SequenceBuilder) Repeat(n int, s InputSequence) *SequenceBuilder {
	if b.err != nil || n == 0 {
		return b
	}
	if n < 0 || len(s.Steps) > (MaxBuilderSteps-len(b.steps))/n {
		b.err = ErrSequenceLimit
		return b
	}
	if len(s.Steps) == 0 {
		return b
	}
	events, textBytes := 0, 0
	for _, step := range s.Steps {
		left := (MaxBuilderEvents-b.events)/n - events
		if len(step.Mouse) > left || len(step.Keyboard) > left-len(step.Mouse) {
			b.err = ErrSequenceLimit
			return b
		}
		events += len(step.Mouse) + len(step.Keyboard)
		for _, e := range step.Keyboard {
			if len(e.Text) > (MaxBuilderTextBytes-b.textBytes)/n-textBytes {
				b.err = ErrSequenceLimit
				return b
			}
			textBytes += len(e.Text)
		}
	}
	b.events += events * n
	b.textBytes += textBytes * n
	// Keep a single immutable copy until Build snapshots every occurrence.
	steps := cloneInputSteps(s.Steps)
	b.steps = slices.Grow(b.steps, len(steps)*n)
	for range n {
		b.steps = append(b.steps, steps...)
	}
	return b
}

// Name assigns a local diagnostic label to the last step, if present.
// Names stay with the builder, outside the sequence and execution report.
func (b *SequenceBuilder) Name(label string) *SequenceBuilder {
	if len(b.steps) != 0 && b.err == nil {
		if b.names == nil {
			b.names = make(map[int]string)
		}
		b.names[len(b.steps)-1] = label
	}
	return b
}

// StepName looks up a zero-based step from a validation or execution error
// or report. It returns an empty string for unnamed or absent steps.
func (b *SequenceBuilder) StepName(index int) string { return b.names[index] }

// Build returns an independent snapshot. If expansion failed it returns
// an invalid step, never a runnable prefix. Use BuildChecked for dynamic
// counts and to distinguish limit errors from invalid events.
func (b *SequenceBuilder) Build() InputSequence {
	if b.err != nil {
		return NewInputSequence(InputStep{Kind: invalidExpansion})
	}
	return NewInputSequence(b.steps...)
}

// BuildChecked returns a validated sequence or the builder/validation error.
func (b *SequenceBuilder) BuildChecked() (InputSequence, error) {
	if b.err != nil {
		return InputSequence{}, b.err
	}
	if err := validateInputSteps(b.steps, nil); err != nil {
		return InputSequence{}, err
	}
	return b.Build(), nil
}

const invalidExpansion InputStepKind = 254

func invalidStepError(kind InputStepKind) error {
	if kind == invalidExpansion {
		return ErrSequenceLimit
	}
	return unsupported("unknown input sequence step")
}
