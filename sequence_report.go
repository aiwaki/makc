package makc

import (
	"context"
	"errors"
	"slices"
	"time"
)

// ExecutionReport describes one RunWithReport call. It contains neither
// input text nor backend error messages. Counts refer to logical events,
// not native packets. Acknowledgment does not prove delivery to an app.
type ExecutionReport struct {
	CompletedSteps    int
	ConfirmedEvents   int           // Excludes pauses and recovery.
	PlannedPause      time.Duration // All programmed delays; zero if the run never started.
	Elapsed           time.Duration // Wall time under the input lock, including cleanup.
	VirtualElapsed    time.Duration // Simulated delays consumed by a virtual test client.
	FailedStep        int           // Zero-based or -1 if no step failed.
	FailedEvent       int           // Within FailedStep, counting inline pauses; -1 if unknown.
	DeliveryUncertain bool          // A native call or acknowledgment was inconclusive.
	RecoveryAttempts  int
	RecoveryReleases  int      // Confirmed releases during cleanup.
	RemainingHolds    []string // Possible holds from this run only, not OS state.
}

// RunWithReport runs the same execution and cleanup path as Run. Call
// Preflight first to check backend-specific restrictions. On error the
// returned report is still usable; inspect the error for both causes.
func (c *Client) RunWithReport(ctx context.Context, s InputSequence) (ExecutionReport, error) {
	t := executionTrace{ExecutionReport: ExecutionReport{FailedStep: -1, FailedEvent: -1}}
	err := c.withInput(ctx, func(ctx context.Context) error {
		start := time.Now()
		for _, step := range s.Steps {
			switch step.Kind {
			case InputStepPause:
				t.addPause(step.Duration)
			case InputStepKeyboard:
				for _, e := range step.Keyboard {
					if d, ok := keyboardPause(e); ok {
						t.addPause(d)
					}
				}
			case InputStepMouse:
				for _, e := range step.Mouse {
					if d, ok := mousePause(e); ok {
						t.addPause(d)
					}
				}
			}
		}
		err := c.executeInput(ctx, s.Steps, &t)
		t.Elapsed = time.Since(start)
		if b, ok := c.backend.(*testInputBackend); ok && b.clock != nil {
			t.VirtualElapsed = b.clock.elapsed
		}
		return err
	})
	for control := range t.held {
		t.RemainingHolds = append(t.RemainingHolds, describeSequenceControl(control))
	}
	slices.Sort(t.RemainingHolds)
	return t.ExecutionReport, err
}

type executionTrace struct {
	ExecutionReport
	held map[inputControl]bool
}

func (t *executionTrace) addPause(d time.Duration) {
	t.PlannedPause = addSequencePause(t.PlannedPause, d)
}

func (t *executionTrace) observe(control inputControl, state State) {
	if state == Up {
		delete(t.held, control)
		return
	}
	if t.held == nil {
		t.held = make(map[inputControl]bool)
	}
	t.held[control] = true
}

// A native failure without a progress count could follow any press. Do
// not treat those presses as acknowledged, or send speculative releases.
func (t *executionTrace) possiblePress(event any) {
	switch e := event.(type) {
	case MouseEvent:
		if control, state, ok := mouseControl(e); ok && state == Down {
			t.observe(control, state)
		}
	case KeyboardEvent:
		if control, state, ok := keyboardControl(e); ok && state == Down {
			t.observe(control, state)
		}
	}
}

func (t *executionTrace) recovery(control inputControl, err error) {
	t.RecoveryAttempts++
	var partial *batchError
	if errors.As(err, &partial) {
		t.DeliveryUncertain = t.DeliveryUncertain || partial.uncertain
	}
	if err == nil || partial != nil && partial.confirmed == 1 {
		t.RecoveryReleases++
		delete(t.held, control)
	}
}
