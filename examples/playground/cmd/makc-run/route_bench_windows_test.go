package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

func TestLiveRouteToleranceBenchmark(t *testing.T) {
	if os.Getenv("MAKC_LIVE_ROUTE_BENCH") != "1" {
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
	near := makc.Point{X: end.X + 5, Y: end.Y}
	shift := func(p makc.Point) makc.Point { return makc.Point{X: p.X + 30, Y: p.Y + 30} }
	type routeCase struct {
		gestureCase
		templateGap time.Duration
		tolerances  []string
		check       bool
	}
	target := []makc.Point{anchor, corner, end}
	nearby := []makc.Point{anchor, corner, near}
	shifted := []makc.Point{shift(anchor), shift(corner), shift(end)}
	control := func(name string, path []makc.Point, planned, replayed time.Duration, expect bool, tolerances ...string) routeCase {
		c := gestureCase{name: name, before: path[:1], moves: path[1:], gap: replayed, expect: expect}
		return routeCase{gestureCase: c, templateGap: planned, tolerances: tolerances, check: true}
	}
	cases := []routeCase{
		control("exact/default", target, gestureGap, gestureGap, true),
		control("near/default", nearby, gestureGap, gestureGap, false),
		control("near/radius", nearby, gestureGap, gestureGap, true, "-route-radius", "6"),
		control("shifted/radius", shifted, gestureGap, gestureGap, false, "-route-radius", "6"),
		control("early/default", target, 300*time.Millisecond, gestureGap, false),
		control("early/custom", target, 300*time.Millisecond, gestureGap, true, "-route-early", "250ms"),
		control("late/default", target, gestureGap, 450*time.Millisecond, false),
		control("late/custom", target, gestureGap, 450*time.Millisecond, true, "-route-late", "500ms"),
	}
	for _, ms := range []int{0, 8, 16, 32, 80} {
		gap := time.Duration(ms) * time.Millisecond
		c := gestureCase{name: fmt.Sprintf("pause-%02dms/default", ms),
			before: target[:1], moves: target[1:], gap: gap, expect: true}
		cases = append(cases, routeCase{gestureCase: c, templateGap: gap})
		c.name = fmt.Sprintf("pause-%02dms/wider-time", ms)
		cases = append(cases, routeCase{gestureCase: c, templateGap: gap,
			tolerances: []string{"-route-early", "150ms", "-route-late", "500ms"}})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 210*time.Second)
	defer cancel()
	paths := make([]gestureCase, 0, len(cases))
	for _, c := range cases {
		paths = append(paths, c.gestureCase)
	}
	cursor := openGestureCursor(t, ctx, start, paths)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			template := gestureTemplate(t, []makc.Point{anchor, corner, end}, gestureGap, c.templateGap)
			runs := gestureRuns
			if c.check {
				runs = 3
			}
			var trials []gestureTrial
			for i := 0; i < runs; i++ {
				gate := replaygate.Dir(t.TempDir())
				args := append([]string{"-gate", string(gate), "-route-check", template}, c.tolerances...)
				trial, err := runGestureTrial(ctx, cursor, observer, args, gate, start, c.gestureCase)
				if err != nil {
					t.Fatalf("trial %d: %v", i+1, err)
				}
				trials = append(trials, trial)
			}
			report := summarizeGestureTrials(c.expect, trials)
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s", data)
			if c.check && (report.Missed != 0 || report.FalseMatchEvents != 0) {
				t.Errorf("unexpected fixed route result with options %q", c.tolerances)
			}
		})
		if t.Failed() {
			return
		}
	}
}
