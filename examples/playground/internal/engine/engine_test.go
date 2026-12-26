package engine

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aiwaki/makc"
)

func intValue(n int) *int { return &n }

func TestInspectBuildsPlanWithoutWaiting(t *testing.T) {
	inspection, err := Inspect([]Step{
		{Kind: "move", X: intValue(120), Y: intValue(70)},
		{Kind: "move", X: intValue(10), Y: intValue(-20), Relative: true},
		{Kind: "pause", DelayMS: intValue(5000)},
		{Kind: "key", Action: "down", Key: "leftshift"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Plan.EventCount != 3 || inspection.Plan.PauseDuration != 5*time.Second ||
		!reflect.DeepEqual(inspection.Batches, []BatchLocation{{Step: 0, Count: 1}, {Step: 1, Count: 1}, {Step: 3, Count: 1}}) {
		t.Fatalf("unexpected plan: %+v", inspection)
	}
	if last := inspection.Path[len(inspection.Path)-1]; last != (PathPoint{X: 130, Y: 50, Step: 1}) {
		t.Fatalf("unexpected end of path: %+v", last)
	}
	warnings := inspection.Plan.Warnings
	if len(warnings) != 1 || warnings[0].StepIndex != 3 || warnings[0].Kind != makc.SequenceUnmatchedPress {
		t.Fatalf("expected a warning at step 3, got %+v", warnings)
	}
}

func TestInspectReportsInvalidStep(t *testing.T) {
	_, err := Inspect([]Step{{Kind: "pause", DelayMS: intValue(0)}, {Kind: "move", X: intValue(1)}})
	if err == nil || DescribeError(err).Step != 1 {
		t.Fatalf("expected a coordinate error at step 1, got %v", err)
	}
}

func TestSimulateRecoversAcceptedControls(t *testing.T) {
	steps := []Step{
		{Kind: "move", X: intValue(30), Y: intValue(60)},
		{Kind: "key", Action: "down", Key: "a"},
		{Kind: "mouse", Action: "click", Button: "left"},
		{Kind: "move", X: intValue(160), Y: intValue(120)},
		{Kind: "key", Action: "up", Key: "a"},
	}
	for _, mode := range []string{"partial", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			trace, err := Simulate(context.Background(), steps, Fault{Mode: mode, Step: 2, Accepted: 1})
			if err != nil {
				t.Fatal(err)
			}
			want := "failed"
			if mode == "cancel" {
				want = "canceled"
			}
			if trace.Outcome != want || trace.FailedStep != 2 || trace.Accepted != 3 || trace.Released != 2 || len(trace.Held) != 0 {
				t.Fatalf("unexpected trace: %+v", trace)
			}
			if len(trace.Attempts) != 5 || trace.Attempts[2].Accepted != 1 || len(trace.Attempts[2].Events) != 2 {
				t.Fatalf("missing partial batch: %+v", trace.Attempts)
			}
			for i, label := range []string{"left button", "Key A"} {
				recovery := trace.Attempts[i+3]
				if !recovery.Recovery || !reflect.DeepEqual(recovery.Events, []TraceEvent{{Label: label, State: "up"}}) {
					t.Fatalf("unexpected recovery: %+v", recovery)
				}
			}
			if len(trace.Path) != 2 || trace.Path[1].X != 30 {
				t.Fatalf("the unsent move should not appear in the trace: %+v", trace.Path)
			}
		})
	}
}

func TestSimulateRejectsFaultOnPause(t *testing.T) {
	_, err := Simulate(context.Background(), []Step{{Kind: "pause", DelayMS: intValue(0)}}, Fault{Mode: "partial", Step: 0})
	if err == nil || DescribeError(err).Step != 0 {
		t.Fatalf("expected a fault target error, got %v", err)
	}
}
