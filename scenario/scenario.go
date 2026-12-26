package scenario

import (
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/aiwaki/makc"
)

// Step is one JSON v1 operation. Pointer fields distinguish a missing number from zero.
type Step struct {
	Kind     string `json:"kind"`
	Action   string `json:"action,omitempty"`
	X        *int   `json:"x,omitempty"`
	Y        *int   `json:"y,omitempty"`
	Relative bool   `json:"relative,omitempty"`
	Button   string `json:"button,omitempty"`
	Key      string `json:"key,omitempty"`
	DelayMS  *int   `json:"delayMs,omitempty"`
	Text     string `json:"text,omitempty"`
	Delta    *int   `json:"delta,omitempty"`
	Axis     string `json:"axis,omitempty"`
}

// Problem locates a diagnostic. Step is zero-based, or -1 for a document error.
type Problem struct {
	Step    int    `json:"step"`
	Message string `json:"message"`
}

func (p *Problem) Error() string { return p.Message }

// DescribeError extracts a location from a decoder or compiler error.
func DescribeError(err error) *Problem {
	if err == nil {
		return nil
	}
	var problem *Problem
	if errors.As(err, &problem) {
		return problem
	}
	var documentErr *documentStepError
	if errors.As(err, &documentErr) {
		return &Problem{Step: documentErr.index, Message: documentErr.err.Error()}
	}
	var validation *makc.SequenceValidationError
	if errors.As(err, &validation) {
		return &Problem{Step: validation.StepIndex, Message: validation.Err.Error()}
	}
	return &Problem{Step: -1, Message: err.Error()}
}

// PathPoint is a logical pointer position; step -1 is the assumed origin.
type PathPoint struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Step int `json:"step"`
}

// BatchLocation maps a logical input batch to its source step.
type BatchLocation struct {
	Step  int `json:"step"`
	Count int `json:"count"`
}

// Inspection is an offline plan, without the original text payloads.
type Inspection struct {
	Plan    makc.SequencePlan `json:"plan"`
	Path    []PathPoint       `json:"path"`
	Batches []BatchLocation   `json:"batches"`
}

// Inspect checks the replay limits without executing the scenario.
func Inspect(steps []Step) (Inspection, error) {
	_, inspection, err := Compile(steps)
	return inspection, err
}

// InspectAnalysis validates a larger scenario without waiting or creating a client.
func InspectAnalysis(steps []Step) (Inspection, error) {
	_, inspection, err := compile(steps, analysisLimits)
	return inspection, err
}

// PreflightAnalysis checks a larger offline plan against a target. If
// compilation succeeds the inspection is available even for unsupported
// targets. No executable sequence is returned by the analysis profile.
func PreflightAnalysis(steps []Step, target makc.Target) (Inspection, makc.PreflightReport, error) {
	seq, inspection, err := compile(steps, analysisLimits)
	if err != nil {
		return Inspection{}, makc.PreflightReport{}, err
	}
	report, err := seq.Preflight(target)
	return inspection, report, err
}

// Compile validates the scenario and freezes the sequence used by the planner.
func Compile(steps []Step) (makc.InputSequence, Inspection, error) {
	return compile(steps, replayLimits)
}

func compile(steps []Step, limits scenarioLimits) (makc.InputSequence, Inspection, error) {
	if len(steps) > limits.steps {
		return makc.InputSequence{}, Inspection{}, &Problem{-1, fmt.Sprintf("A scenario can have at most %d steps.", limits.steps)}
	}
	var inspection Inspection
	inspection.Path = []PathPoint{{Step: -1}}
	input := make([]makc.InputStep, 0, len(steps))
	for i, step := range steps {
		converted, err := compileStep(step)
		if err != nil {
			return makc.InputSequence{}, Inspection{}, &Problem{i, err.Error()}
		}
		input = append(input, converted)
		for _, event := range converted.Mouse {
			if event.Kind == makc.MouseEventMove {
				inspection.Path = appendMove(inspection.Path, event.Move, i)
			}
		}
	}
	seq := makc.InputSequence{Steps: input}
	plan, err := seq.DryRun()
	if err != nil {
		return makc.InputSequence{}, Inspection{}, err
	}
	if limits.totalPause != 0 && plan.PauseDuration > limits.totalPause {
		return makc.InputSequence{}, Inspection{}, &Problem{-1, fmt.Sprintf("Programmed pauses cannot total more than %d seconds.", limits.totalPause/time.Second)}
	}
	inspection.Plan = plan
	for i, step := range plan.Steps {
		// Each input-producing editor step compiles to one batch without pauses.
		if step.EventCount != 0 {
			inspection.Batches = append(inspection.Batches, BatchLocation{Step: i, Count: step.EventCount})
		}
	}
	return seq, inspection, nil
}

func compileStep(step Step) (makc.InputStep, error) {
	switch step.Kind {
	case "move":
		if !within(step.X, -10000, 10000) || !within(step.Y, -10000, 10000) {
			return makc.InputStep{}, errors.New("Enter integer X and Y coordinates between -10000 and 10000.")
		}
		return makc.MoveStep(makc.MouseMove{X: *step.X, Y: *step.Y, Relative: step.Relative}), nil
	case "pause":
		if !within(step.DelayMS, 0, 5000) {
			return makc.InputStep{}, errors.New("Enter a whole number of milliseconds from 0 to 5000.")
		}
		return makc.PauseStep(time.Duration(*step.DelayMS) * time.Millisecond), nil
	case "mouse":
		button, err := makc.ParseMouseButton(step.Button)
		if err != nil {
			return makc.InputStep{}, errors.New("Unknown mouse button.")
		}
		switch step.Action {
		case "click":
			// A v1 click is always one down/up pair, regardless of app defaults.
			return makc.ClickStep(button, makc.ClickWithHold(0)), nil
		case "down":
			return makc.MouseStep(makc.MouseButtonEvent(button, makc.Down)), nil
		case "up":
			return makc.MouseStep(makc.MouseButtonEvent(button, makc.Up)), nil
		}
		return makc.InputStep{}, errors.New("Choose click, press, or release.")
	case "key":
		key, err := makc.ParseKey(step.Key)
		if err != nil {
			return makc.InputStep{}, errors.New("Unknown key.")
		}
		switch step.Action {
		case "tap":
			return makc.KeyTapStep(key, 0), nil
		case "down":
			return makc.KeyboardStep(makc.KeyDownEvent(key)), nil
		case "up":
			return makc.KeyboardStep(makc.KeyUpEvent(key)), nil
		}
		return makc.InputStep{}, errors.New("Choose tap, press, or release.")
	case "text":
		if count := utf8.RuneCountInString(step.Text); !utf8.ValidString(step.Text) || count == 0 || count > 256 {
			return makc.InputStep{}, errors.New("Text must contain 1 to 256 characters.")
		}
		return makc.KeyboardStep(makc.TextEvent(step.Text)), nil
	case "scroll":
		if !within(step.Delta, -12000, 12000) || *step.Delta == 0 {
			return makc.InputStep{}, errors.New("Enter a nonzero integer scroll delta from -12000 to 12000.")
		}
		switch step.Axis {
		case "vertical":
			return makc.MouseStep(makc.MouseWheelEvent(*step.Delta)), nil
		case "horizontal":
			return makc.MouseStep(makc.MouseHWheelEvent(*step.Delta)), nil
		}
		return makc.InputStep{}, errors.New("Choose vertical or horizontal scroll.")
	default:
		return makc.InputStep{}, errors.New("Unknown step type.")
	}
}

func within(value *int, low, high int) bool {
	return value != nil && *value >= low && *value <= high
}

func appendMove(path []PathPoint, move makc.MouseMove, step int) []PathPoint {
	x, y := move.X, move.Y
	if move.Relative {
		last := path[len(path)-1]
		x += last.X
		y += last.Y
	}
	return append(path, PathPoint{X: x, Y: y, Step: step})
}
