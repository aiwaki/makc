package engine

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

type Fault struct {
	Mode     string `json:"mode"`
	Step     int    `json:"step"`
	Accepted int    `json:"accepted"`
}

type Attempt struct {
	Step     int          `json:"step"`
	Recovery bool         `json:"recovery"`
	Accepted int          `json:"accepted"`
	Events   []TraceEvent `json:"events"`
	Error    string       `json:"error,omitempty"`
}

type TraceEvent struct {
	Label string `json:"label"`
	State string `json:"state,omitempty"`
}

type Trace struct {
	Outcome      string      `json:"outcome"`
	FailedStep   int         `json:"failedStep"`
	Error        string      `json:"error,omitempty"`
	ReleaseError string      `json:"releaseError,omitempty"`
	Attempts     []Attempt   `json:"attempts"`
	Path         []PathPoint `json:"path"`
	Held         []string    `json:"held"`
	Accepted     int         `json:"accepted"`
	Released     int         `json:"released"`
}

func Simulate(ctx context.Context, steps []Step, fault Fault) (Trace, error) {
	seq, inspection, err := compile(steps)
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
	client, recorder := makc.NewTestClient(func(callCtx context.Context, batch makc.TestBatch) (int, error) {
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
	})
	defer client.Close()

	runErr := client.Run(ctx, seq)
	return traceOf(recorder.Batches(), sources, runErr), nil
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
		if attempt.Recovery {
			trace.Released += result.Confirmed
		} else {
			trace.Accepted += result.Confirmed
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
