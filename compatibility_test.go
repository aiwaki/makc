package makc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/scenario"
)

// Keep these examples independent of private types and real desktops. They
// are compatibility checks for callers upgrading within the v1 series.
func TestV1ReportAndErrorChain(t *testing.T) {
	failedRelease := errors.New("release failed")
	client, log := makc.NewTestClientWithOptions(makc.WithVirtualTime(),
		makc.WithTestSend(func(_ context.Context, b makc.TestBatch) (int, error) {
			if b.Len() == 2 {
				return 1, nil
			}
			return 0, failedRelease
		}))
	defer client.Close()
	seq, err := makc.Sequence().Wait(time.Second).Tap(makc.KeyEnter).BuildChecked()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seq.Preflight(makc.TargetTest); err != nil {
		t.Fatal(err)
	}
	if len(log.Batches()) != 0 {
		t.Fatal("preflight sent a batch")
	}
	r, err := client.RunWithReport(context.Background(), seq)
	var exec *makc.SequenceExecutionError
	if !errors.As(err, &exec) || !errors.Is(err, io.ErrShortWrite) || !errors.Is(err, failedRelease) ||
		!errors.Is(exec.ReleaseErr, failedRelease) || exec.StepIndex != 1 {
		t.Fatalf("execution and release causes: %v", err)
	}
	if r.CompletedSteps != 1 || r.FailedStep != 1 || r.FailedEvent != 1 || r.ConfirmedEvents != 1 ||
		r.RecoveryAttempts != 1 || r.RecoveryReleases != 0 || len(r.RemainingHolds) != 1 ||
		r.VirtualElapsed != time.Second || len(log.Batches()) != 2 {
		t.Fatalf("partial send: %+v", r)
	}
}

func TestV1CancellationAndReuse(t *testing.T) {
	client, log := makc.NewTestClientWithOptions(makc.WithVirtualTime())
	defer client.Close()
	ctx := context.Background()
	body := makc.Sequence().Wait(time.Hour).Build()
	seq := makc.Sequence().HoldButton(makc.ButtonLeft, body).Build()
	if !log.CancelAfter(10 * time.Millisecond) {
		t.Fatal("virtual time unavailable")
	}
	r, err := client.RunWithReport(ctx, seq)
	if !errors.Is(err, context.Canceled) || r.RecoveryReleases != 1 || len(r.RemainingHolds) != 0 || r.VirtualElapsed != 10*time.Millisecond {
		t.Fatalf("cancel: %+v %v", r, err)
	}
	if err := client.RunChecked(ctx, makc.Sequence().Tap(makc.KeyEnter).Build()); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if err := client.Run(ctx, seq); !errors.Is(err, makc.ErrClosed) {
		t.Fatalf("after Close: %v", err)
	}
}

func TestV1ScenarioInterchange(t *testing.T) {
	left := makc.Display{Origin: makc.Point{X: -100}, Size: makc.Point{X: 100, Y: 100}}
	p, err := left.PointFromImage(makc.Point{X: 60, Y: 80}, makc.Point{X: 200, Y: 200})
	if err != nil || p != (makc.Point{X: -70, Y: 40}) {
		t.Fatalf("point %v: %v", p, err)
	}
	doc, err := scenario.RecordPointer([]scenario.PointerSample{
		{X: p.X, Y: p.Y, Button: "left", Action: "down"},
		{AtMS: 80, X: p.X, Y: p.Y, Button: "left", Action: "up"},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := scenario.ReadDocument(bytes.NewReader(raw))
	if err != nil || replay.Version != 1 {
		t.Fatalf("read %s: %v", raw, err)
	}
	plan, err := scenario.InspectAnalysis(replay.Steps)
	if err != nil || plan.Plan.EventCount != 3 || plan.Plan.PauseDuration != 80*time.Millisecond {
		t.Fatalf("plan %+v: %v", plan, err)
	}
	trace, err := scenario.SimulateVirtual(context.Background(), replay.Steps, replay.SimulationFault())
	if err != nil || trace.Outcome != "completed" || trace.Accepted != 3 || len(trace.Held) != 0 || trace.Report.VirtualElapsed != plan.Plan.PauseDuration {
		t.Fatalf("simulation %+v: %v", trace, err)
	}
	want := []scenario.PathPoint{{Step: -1}, {Step: 0, X: -70, Y: 40}}
	if !slices.Equal(plan.Path, want) || !slices.Equal(trace.Path, want) {
		t.Fatalf("coordinates changed: plan %v, trace %v, want %v", plan.Path, trace.Path, want)
	}
}
