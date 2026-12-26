package scenario

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/aiwaki/makc"
)

// Fault selects an optional partial send or cancellation at a zero-based step.
type Fault struct {
	Mode     string `json:"mode"`
	Step     int    `json:"step"`
	Accepted int    `json:"accepted"`
}

// Attempt describes one simulated batch, including recovery.
type Attempt struct {
	Step     int          `json:"step"`
	Recovery bool         `json:"recovery"`
	Accepted int          `json:"accepted"`
	Events   []TraceEvent `json:"events"`
	Error    string       `json:"error,omitempty"`
}

// TraceEvent describes a logical event without text contents.
type TraceEvent struct {
	Label string `json:"label"`
	State string `json:"state,omitempty"`
}

// Trace is a headless run result. An intentional fault is a result, not a Go error.
type Trace struct {
	Report       makc.ExecutionReport `json:"report"`
	Outcome      string               `json:"outcome"`
	FailedStep   int                  `json:"failedStep"`
	Error        string               `json:"error,omitempty"`
	ReleaseError string               `json:"releaseError,omitempty"`
	Attempts     []Attempt            `json:"attempts"`
	Path         []PathPoint          `json:"path"`
	Held         []string             `json:"held"`
	Accepted     int                  `json:"accepted"`
	Released     int                  `json:"released"`
}

// Simulate waits for programmed pauses and respects cancellation.
func Simulate(ctx context.Context, steps []Step, fault Fault) (Trace, error) {
	return simulate(ctx, steps, fault, false)
}

// SimulateVirtual runs the same test backend without sleeping.
func SimulateVirtual(ctx context.Context, steps []Step, fault Fault) (Trace, error) {
	return simulate(ctx, steps, fault, true)
}

func simulate(ctx context.Context, steps []Step, fault Fault, virtual bool) (Trace, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Trace{}, err
	}
	seq, inspection, err := Compile(steps)
	if err != nil {
		return Trace{}, err
	}
	target, err := faultBatch(inspection, fault)
	if err != nil {
		return Trace{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var sources []int
	nextBatch := 0
	faultFired := false
	send := func(callCtx context.Context, batch makc.TestBatch) (int, error) {
		// Release attempts get a fresh context even when the run was canceled.
		if faultFired || (ctx.Err() != nil && callCtx.Err() == nil) {
			sources = append(sources, -1)
			return batch.Len(), nil
		}
		if nextBatch >= len(inspection.Batches) {
			sources = append(sources, -1)
			return 0, errors.New("Unexpected input batch.")
		}
		i := nextBatch
		nextBatch++
		sources = append(sources, inspection.Batches[i].Step)
		if err := callCtx.Err(); err != nil {
			return 0, err
		}
		if i != target {
			return batch.Len(), nil
		}
		faultFired = true
		if fault.Mode == "cancel" {
			cancel()
			return fault.Accepted, context.Canceled
		}
		return fault.Accepted, io.ErrShortWrite
	}
	opts := []makc.TestOption{makc.WithTestSend(send)}
	if virtual {
		opts = append(opts, makc.WithVirtualTime())
	}
	client, recorder := makc.NewTestClientWithOptions(opts...)
	defer client.Close()

	report, runErr := client.RunWithReport(ctx, seq)
	trace := traceOf(recorder.Batches(), sources, runErr)
	trace.Report = report
	trace.Accepted, trace.Released = report.ConfirmedEvents, report.RecoveryReleases
	return trace, nil
}

func faultBatch(inspection Inspection, fault Fault) (int, error) {
	switch fault.Mode {
	case "", "none":
		return -1, nil
	case "partial", "cancel":
	default:
		return -1, &Problem{-1, "Unknown fault mode."}
	}
	for i, batch := range inspection.Batches {
		if batch.Step != fault.Step {
			continue
		}
		maximum := batch.Count
		if fault.Mode == "partial" {
			maximum--
		}
		if fault.Accepted < 0 || fault.Accepted > maximum {
			return -1, &Problem{fault.Step, fmt.Sprintf("Accepted events must be between 0 and %d.", maximum)}
		}
		return i, nil
	}
	return -1, &Problem{fault.Step, "Choose a step that sends input events."}
}

func traceOf(results []makc.TestBatchResult, sources []int, runErr error) Trace {
	trace := Trace{Outcome: "completed", FailedStep: -1, Path: []PathPoint{{Step: -1}}}
	if runErr != nil {
		trace.Outcome = "failed"
		trace.Error = runErr.Error()
		var stepErr *makc.SequenceExecutionError
		if errors.As(runErr, &stepErr) {
			trace.FailedStep = stepErr.StepIndex
			trace.Error = stepErr.Err.Error()
			if stepErr.ReleaseErr != nil {
				trace.ReleaseError = stepErr.ReleaseErr.Error()
			}
			if errors.Is(stepErr.Err, context.Canceled) {
				trace.Outcome = "canceled"
			}
		} else if errors.Is(runErr, context.Canceled) {
			trace.Outcome = "canceled"
		}
	}
	held := make(map[string]bool)
	for i, result := range results {
		step := sources[i]
		attempt := Attempt{Step: step, Recovery: step < 0, Accepted: result.Confirmed}
		if result.Err != nil {
			attempt.Error = result.Err.Error()
		}
		for k, event := range result.Batch.Mouse {
			var entry TraceEvent
			switch event.Kind {
			case makc.MouseEventMove:
				if event.Move.Relative {
					entry.Label = fmt.Sprintf("Move by (%+d, %+d)", event.Move.X, event.Move.Y)
				} else {
					entry.Label = fmt.Sprintf("Move to (%d, %d)", event.Move.X, event.Move.Y)
				}
				if k < result.Confirmed {
					trace.Path = appendMove(trace.Path, event.Move, step)
				}
			case makc.MouseEventButton:
				entry = TraceEvent{Label: event.Button.String() + " button", State: event.State.String()}
			case makc.MouseEventWheel:
				entry.Label = fmt.Sprintf("Vertical scroll %+d", event.Delta)
			case makc.MouseEventHWheel:
				entry.Label = fmt.Sprintf("Horizontal scroll %+d", event.Delta)
			}
			attempt.Events = append(attempt.Events, entry)
			if k < result.Confirmed && entry.State != "" {
				held[entry.Label] = event.State == makc.Down
			}
		}
		for k, event := range result.Batch.Keyboard {
			var entry TraceEvent
			switch event.Kind {
			case makc.KeyboardEventKey:
				name := strings.ToUpper(event.Key.String())
				if name == "UNKNOWN" {
					name = fmt.Sprintf("0x%X", uint16(event.Key))
				}
				entry = TraceEvent{Label: "Key " + name, State: event.State.String()}
			case makc.KeyboardEventText:
				entry.Label = fmt.Sprintf("Text (%d characters)", utf8.RuneCountInString(event.Text))
			}
			attempt.Events = append(attempt.Events, entry)
			if k < result.Confirmed && entry.State != "" {
				held[entry.Label] = event.State == makc.Down
			}
		}
		trace.Attempts = append(trace.Attempts, attempt)
	}
	for label, down := range held {
		if down {
			trace.Held = append(trace.Held, label)
		}
	}
	slices.Sort(trace.Held)
	return trace
}
