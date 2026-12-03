package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
)

func TestLiveReplayWithObserver(t *testing.T) {
	fixture := os.Getenv("MAKC_LIVE_REPLAY_FIXTURE")
	if fixture == "" {
		t.Skip("opt-in Windows VM test: requires a mouse-only fixture and observer")
	}
	observer, model := os.Getenv("MAKC_LIVE_OBSERVER"), os.Getenv("MAKC_LIVE_MODEL")
	if observer == "" {
		t.Fatal("set MAKC_LIVE_OBSERVER")
	}
	file, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := engine.ReadScenario(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	sequence, inspection, err := engine.Compile(steps)
	if err != nil {
		t.Fatal(err)
	}
	var waypoints []makc.Point
	for _, step := range steps {
		switch {
		case step.Kind == "move" && !step.Relative:
			waypoints = append(waypoints, makc.Point{X: *step.X, Y: *step.Y})
		case step.Kind == "pause":
		default:
			t.Fatal("live verification only accepts absolute moves and pauses")
		}
	}
	if len(waypoints) < 3 || len(steps) < 2 || steps[0].Kind != "move" ||
		steps[1].Kind != "pause" || *steps[1].DelayMS < 1000 {
		t.Fatal("fixture needs three moves and a one-second pause after the anchor")
	}
	for i := 1; i < len(waypoints); i++ {
		if waypoints[i] == waypoints[i-1] {
			t.Fatal("consecutive waypoints must differ")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b, err := backendFor("windows", inspection.Plan)
	if err != nil {
		t.Fatal(err)
	}
	backend, err := openDesktop(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	client := backend.(*makc.Client)
	defer client.Close()
	origin, err := client.Mouse.Position(ctx)
	if err != nil {
		t.Fatal(err)
	}
	screen, err := client.Mouse.ScreenSize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inside := func(p makc.Point) bool { return p.X >= 0 && p.Y >= 0 && p.X < screen.X && p.Y < screen.Y }
	for _, point := range append([]makc.Point{origin}, waypoints...) {
		if !inside(point) {
			t.Fatalf("point %+v is outside the primary monitor", point)
		}
	}
	for _, button := range []makc.MouseButton{makc.ButtonLeft, makc.ButtonRight, makc.ButtonMiddle, makc.ButtonX1, makc.ButtonX2} {
		down, err := client.Mouse.Down(ctx, button)
		if err != nil || down {
			t.Fatalf("cannot run while a mouse button may be held: %v", err)
		}
	}
	defer func() {
		restore, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		if p, err := client.Mouse.Position(restore); err == nil && p == waypoints[len(waypoints)-1] {
			if err := client.Mouse.MoveTo(restore, origin.X, origin.Y); err != nil {
				t.Error(err)
			}
		}
	}()

	if n, elapsed, err := sampleReplay(ctx, client, sequence, waypoints, nil); err != nil {
		t.Fatalf("without observer: %d/%d waypoints, %v", n, len(waypoints), err)
	} else {
		t.Logf("without observer: %d/%d waypoints, %s", n, len(waypoints), elapsed.Round(time.Millisecond))
	}
	if err := client.Mouse.MoveTo(ctx, origin.X, origin.Y); err != nil {
		t.Fatal(err)
	}
	observeCtx, stopObserver := context.WithCancel(ctx)
	defer stopObserver()
	var out, stderr bytes.Buffer
	args := []string{"-live", "-duration", "4s"}
	matchName := "route"
	if model != "" {
		args = append(args, "-model", model)
		matchName = "check"
	} else {
		args = append(args, "route="+fixture)
	}
	child := exec.CommandContext(observeCtx, observer, args...)
	child.Stdout, child.Stderr = &out, &stderr
	start := func() error {
		started := time.Now()
		err := child.Start()
		t.Logf("observer process start took %s", time.Since(started).Round(time.Millisecond))
		return err
	}
	n, elapsed, replayErr := sampleReplay(ctx, client, sequence, waypoints, start)
	if child.Process != nil {
		if replayErr != nil {
			stopObserver()
		}
		if err := child.Wait(); err != nil && replayErr == nil {
			replayErr = err
		}
	}
	if replayErr != nil {
		point, _ := client.Mouse.Position(ctx)
		t.Fatalf("with observer: %d/%d waypoints, final=%+v, %v, observer: %q, stderr=%s",
			n, len(waypoints), point, replayErr, &out, &stderr)
	}
	var match patterns.Match
	if err := json.NewDecoder(strings.NewReader(out.String())).Decode(&match); err != nil || match.Pattern != matchName {
		t.Fatalf("expected %s from independent observer, got %q; error=%v; stderr=%s", matchName, &out, err, &stderr)
	}
	t.Logf("with observer: %d/%d waypoints, %s, match=%s, last point=%d",
		n, len(waypoints), elapsed.Round(time.Millisecond), match.Pattern, match.LastPoint)
}

func sampleReplay(ctx context.Context, client *makc.Client, sequence makc.InputSequence, want []makc.Point, start func() error) (next int, elapsed time.Duration, err error) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- client.Run(ctx, sequence) }()
	var attach <-chan error
	if start != nil {
		attached := make(chan error, 1)
		attach = attached
		go func() {
			timer := time.NewTimer(175 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				attached <- ctx.Err()
			case <-timer.C:
				attached <- start()
			}
		}()
	}
	finished := false
	defer func() {
		cancel()
		if !finished {
			<-done
		}
		if attach != nil {
			err = errors.Join(err, <-attach)
		}
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return next, 0, ctx.Err()
		case err := <-attach:
			attach = nil
			if err != nil {
				return next, 0, err
			}
		case <-ticker.C:
			if next >= len(want) {
				continue
			}
			point, err := client.Mouse.Position(ctx)
			if err != nil {
				return next, 0, err
			}
			if point == want[next] {
				next++
			}
		case err := <-done:
			finished = true
			if err == nil && next != len(want) {
				err = errors.New("not all planned waypoints were sampled")
			}
			return next, time.Since(started), err
		}
	}
}
