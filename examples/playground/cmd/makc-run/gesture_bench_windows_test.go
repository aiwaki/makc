package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

const (
	gestureGap   = 80 * time.Millisecond
	gestureGrace = 400 * time.Millisecond
	gestureRuns  = 5
)

type gestureCase struct {
	name   string
	before []makc.Point
	moves  []makc.Point
	after  []makc.Point
	gap    time.Duration
	expect bool
}

func TestLiveGestureBenchmark(t *testing.T) {
	if os.Getenv("MAKC_LIVE_GESTURE_BENCH") != "1" {
		t.Skip("opt-in: moves the cursor on an interactive Windows test desktop")
	}
	observer := os.Getenv("MAKC_LIVE_OBSERVER")
	if observer == "" {
		t.Fatal("set MAKC_LIVE_OBSERVER to pattern-check.exe")
	}

	start := makc.Point{X: 60, Y: 40}
	anchor := makc.Point{X: 100, Y: 100}
	corner := makc.Point{X: 180, Y: 100}
	end := makc.Point{X: 180, Y: 160}
	target := []makc.Point{corner, end}
	cases := []gestureCase{
		{name: "among-motion", before: []makc.Point{{X: 80, Y: 70}, anchor}, moves: target,
			after: []makc.Point{{X: 200, Y: 160}, {X: 220, Y: 160}}, gap: gestureGap, expect: true},
		{name: "lookalike", before: []makc.Point{anchor}, moves: []makc.Point{corner, {X: 220, Y: 140}}, gap: gestureGap},
		{name: "incomplete", before: []makc.Point{anchor}, moves: []makc.Point{corner}},
		{name: "fast-route", before: []makc.Point{anchor}, moves: target, expect: true},
	}
	template := gestureTemplate(t, []makc.Point{anchor, corner, end})
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	cursor := openGestureCursor(t, ctx, start, cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var trials []gestureTrial
			for i := 0; i < gestureRuns; i++ {
				trial, err := runGestureTrial(ctx, cursor, observer, []string{"route=" + template}, "", start, c)
				if err != nil {
					t.Fatalf("trial %d: %v", i+1, err)
				}
				trials = append(trials, trial)
			}
			report, err := json.Marshal(summarizeGestureTrials(c.expect, trials))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("expect=%t %s", c.expect, report)
		})
		if t.Failed() {
			return
		}
	}
}

func openGestureCursor(t *testing.T, ctx context.Context, start makc.Point, cases []gestureCase) *gestureCursor {
	t.Helper()
	client, err := makc.OpenContext(ctx, makc.WithMouseInjection(makc.MouseInjectionSendInput))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	origin, err := client.Mouse.Position(ctx)
	if err != nil {
		t.Fatal(err)
	}
	screen, err := client.Mouse.ScreenSize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	inside := func(p makc.Point) bool { return p.X >= 0 && p.Y >= 0 && p.X < screen.X && p.Y < screen.Y }
	if !inside(origin) || !inside(start) {
		t.Fatal("cursor origin and starting point must be inside the primary monitor")
	}
	for _, c := range cases {
		for _, path := range [][]makc.Point{c.before, c.moves, c.after} {
			for _, p := range path {
				if !inside(p) {
					t.Fatalf("%s: point %+v is outside the primary monitor", c.name, p)
				}
			}
		}
	}

	cursor := &gestureCursor{client: client, last: origin}
	t.Cleanup(func() {
		if cursor.last == origin {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if cursor.check(ctx) == nil {
			if err := client.Mouse.MoveTo(ctx, origin.X, origin.Y); err != nil {
				t.Error(err)
			}
		}
	})
	return cursor
}

func gestureTemplate(t *testing.T, points []makc.Point, gaps ...time.Duration) string {
	t.Helper()
	doc := struct {
		Version int           `json:"version"`
		Steps   []engine.Step `json:"steps"`
	}{Version: 1}
	for i, p := range points {
		if i > 0 && i <= len(gaps) && gaps[i-1] != 0 {
			ms := int(gaps[i-1] / time.Millisecond)
			doc.Steps = append(doc.Steps, engine.Step{Kind: "pause", DelayMS: &ms})
		}
		doc.Steps = append(doc.Steps, engine.Step{Kind: "move", X: &p.X, Y: &p.Y})
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "target.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

type gestureCursor struct {
	client *makc.Client
	last   makc.Point
}

func (c *gestureCursor) check(ctx context.Context) error {
	p, err := c.client.Mouse.Position(ctx)
	if err != nil {
		return err
	}
	if p != c.last {
		return errors.New("cursor is not at the last planned point; use an idle test desktop")
	}
	for _, button := range []makc.MouseButton{makc.ButtonLeft, makc.ButtonRight, makc.ButtonMiddle, makc.ButtonX1, makc.ButtonX2} {
		down, err := c.client.Mouse.Down(ctx, button)
		if err != nil {
			return err
		}
		if down {
			return errors.New("mouse button held; use an idle test desktop")
		}
	}
	return nil
}

func (c *gestureCursor) send(ctx context.Context, path []makc.Point, gap time.Duration) error {
	var steps []makc.InputStep
	for i, p := range path {
		if i != 0 && gap > 0 {
			steps = append(steps, makc.PauseStep(gap))
		}
		steps = append(steps, makc.MoveStep(makc.Abs(p.X, p.Y)))
	}
	if err := c.client.RunSteps(ctx, steps...); err != nil {
		return err
	}
	c.last = path[len(path)-1]
	return nil
}

func runGestureTrial(ctx context.Context, cursor *gestureCursor, observer string, args []string, gate replaygate.Dir, start makc.Point, c gestureCase) (gestureTrial, error) {
	var trial gestureTrial
	if err := cursor.check(ctx); err != nil {
		return trial, err
	}
	if err := cursor.send(ctx, []makc.Point{start}, 0); err != nil {
		return trial, err
	}
	if err := cursor.client.RunSteps(ctx, makc.PauseStep(gestureGap)); err != nil {
		return trial, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, observer, append([]string{"-live", "-announce-ready", "-duration", "1800ms"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return trial, err
	}
	if err := cmd.Start(); err != nil {
		return trial, err
	}
	type result struct {
		matches []time.Time
		ended   time.Time
		err     error
	}
	ready, armed, done := make(chan struct{}), make(chan struct{}), make(chan result, 1)
	go func() {
		var r result
		scanner := bufio.NewScanner(stdout)
		announced, active := false, gate == ""
		for scanner.Scan() {
			at := time.Now()
			if !announced && scanner.Text() == patterns.ReadyLine {
				announced = true
				close(ready)
				continue
			}
			if announced && !active && scanner.Text() == patterns.ArmedLine {
				active = true
				close(armed)
				continue
			}
			var match patterns.Match
			if !announced || !active || json.Unmarshal(scanner.Bytes(), &match) != nil || match.Pattern != "route" || len(r.matches) >= 512 {
				r.err = errors.New("invalid live observer protocol")
				cancel()
				break
			}
			r.matches = append(r.matches, at)
		}
		r.ended = time.Now()
		// Wait follows the read so it cannot close stdout prematurely.
		r.err = errors.Join(r.err, scanner.Err(), cmd.Wait())
		if r.err != nil {
			r.err = fmt.Errorf("observer: %w; stderr: %s", r.err, &stderr)
		} else if !announced {
			r.err = errors.New("observer exited before readiness")
		}
		done <- r
	}()
	defer func() {
		cancel()
		if done != nil {
			<-done
		}
	}()
	wait := func(signal <-chan struct{}, failure string) error {
		select {
		case <-signal:
			return nil
		case r := <-done:
			done = nil
			return errors.Join(errors.New(failure), r.err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := wait(ready, "observer not ready"); err != nil {
		return trial, err
	}
	if gate != "" {
		if err := gate.Notify(replaygate.Arm); err != nil {
			return trial, err
		}
		if err := wait(armed, "observer not armed"); err != nil {
			return trial, err
		}
	}
	if err := cursor.check(ctx); err != nil {
		return trial, err
	}
	if err := cursor.send(ctx, c.before, gestureGap); err != nil {
		return trial, err
	}
	if err := cursor.client.RunSteps(ctx, makc.PauseStep(gestureGap)); err != nil {
		return trial, err
	}
	if err := cursor.check(ctx); err != nil {
		return trial, err
	}
	trial.started = time.Now()
	if err := cursor.send(ctx, c.moves, c.gap); err != nil {
		return trial, err
	}
	trial.finished = time.Now()
	trial.deadline = trial.finished.Add(gestureGrace)
	if err := cursor.client.RunSteps(ctx, makc.PauseStep(time.Until(trial.deadline))); err != nil {
		return trial, err
	}
	if err := cursor.check(ctx); err != nil {
		return trial, err
	}
	if len(c.after) != 0 {
		if err := cursor.send(ctx, c.after, gestureGap); err != nil {
			return trial, err
		}
	}
	afterReplay := time.Now()
	r := <-done
	done = nil
	if r.err != nil {
		return trial, r.err
	}
	if r.ended.Before(afterReplay.Add(gestureGrace)) {
		return trial, errors.New("observer stopped before the post-replay window elapsed")
	}
	trial.matches = r.matches
	return trial, cursor.check(ctx)
}
