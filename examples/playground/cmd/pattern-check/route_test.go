package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/routeopts"
)

func TestRouteChecksTimedScreenPositions(t *testing.T) {
	steps, err := readScenario(filepath.Join("..", "..", "testdata", "corner-replay.json"))
	if err != nil {
		t.Fatal(err)
	}
	type sample struct {
		ms   int
		x, y float64
	}
	for _, tt := range []struct {
		name    string
		samples []sample
		want    bool
	}{
		{"expected route after idle", []sample{{0, 0, 0}, {24, 102, 99}, {1100, 171, 100}, {1224, 180, 101}, {1304, 181, 162}}, true},
		{"same shape moved across screen", []sample{{0, 200, 200}, {1200, 280, 200}, {1280, 280, 260}}, false},
		{"same shape scaled around anchor", []sample{{0, 100, 100}, {1200, 140, 100}, {1280, 140, 130}}, false},
		{"final position only", []sample{{0, 100, 100}, {1280, 180, 160}}, false},
		{"too early", []sample{{0, 100, 100}, {100, 180, 100}, {200, 180, 160}}, false},
		{"too late", []sample{{0, 100, 100}, {1200, 180, 100}, {1531, 180, 160}}, false},
		{"wrong order", []sample{{0, 180, 100}, {15, 100, 100}, {1280, 180, 160}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route, err := compileRoute(steps, routeopts.Defaults())
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(1, 0)
			for i, s := range tt.samples {
				if _, ok := route.Finish(); ok {
					t.Fatal("idle must not complete an unfinished route")
				}
				m, matched := route.observeAt(start.Add(time.Duration(s.ms)*time.Millisecond), patterns.Point{X: s.x, Y: s.y})
				if matched != (tt.want && i == len(tt.samples)-1) {
					t.Fatalf("sample %d: match=%+v, matched=%t", i, m, matched)
				}
				if matched && (m.Pattern != "route" || m.FirstPoint != 2 || m.LastPoint != len(tt.samples)) {
					t.Fatalf("unexpected match record: %+v", m)
				}
			}
		})
	}
}

func TestRouteUsesCustomTolerances(t *testing.T) {
	steps, err := readScenario(filepath.Join("..", "..", "testdata", "corner-replay.json"))
	if err != nil {
		t.Fatal(err)
	}
	defaults := routeopts.Defaults()
	custom := routeopts.Options{Radius: 5, Early: 100 * time.Millisecond, Late: 650 * time.Millisecond}
	for _, tt := range []struct {
		name string
		opts routeopts.Options
		want bool
	}{
		{"all custom", custom, true},
		{"default radius", routeopts.Options{Radius: defaults.Radius, Early: custom.Early, Late: custom.Late}, false},
		{"default early", routeopts.Options{Radius: custom.Radius, Early: defaults.Early, Late: custom.Late}, false},
		{"default late", routeopts.Options{Radius: custom.Radius, Early: custom.Early, Late: defaults.Late}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			route, err := compileRoute(steps, tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(1, 0)
			route.observeAt(start, patterns.Point{X: 104, Y: 100})
			route.observeAt(start.Add(1100*time.Millisecond), patterns.Point{X: 180, Y: 100})
			_, got := route.observeAt(start.Add(1900*time.Millisecond), patterns.Point{X: 185, Y: 160})
			if got != tt.want {
				t.Fatalf("matched = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestRouteResolvesRelativeMovesAndPreservesPauseOffsets(t *testing.T) {
	steps, err := engine.ReadScenario(strings.NewReader(`{"version":1,"steps":[
		{"kind":"move","x":100,"y":100},
		{"kind":"pause","delayMs":80},
		{"kind":"move","x":0,"y":0,"relative":true},
		{"kind":"pause","delayMs":160},
		{"kind":"move","x":2,"y":0,"relative":true}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	route, err := compileRoute(steps, routeopts.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1, 0)
	if _, ok := route.observeAt(start, patterns.Point{X: 100, Y: 100}); ok {
		t.Fatal("route matched at the anchor")
	}
	at := start.Add(240 * time.Millisecond)
	if _, ok := route.observeAt(at, patterns.Point{X: 100, Y: 100}); ok {
		t.Fatal("adjacent checkpoints matched the same position")
	}
	if _, ok := route.observeAt(at, patterns.Point{X: 102, Y: 100}); !ok {
		t.Fatal("relative checkpoint did not match")
	}
	if _, ok := route.observeAt(at, patterns.Point{X: 102, Y: 100}); ok {
		t.Fatal("route matched twice")
	}
}

func TestRouteCheckRequiresLiveReplayGate(t *testing.T) {
	err := run([]string{"-route-check", "ignored.json"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "live replay gate") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestObserverRejectsCustomTolerancesOutsideRouteChecks(t *testing.T) {
	err := run([]string{"-route-late", "700ms", "route=ignored.json"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "require -route-check") {
		t.Fatalf("unexpected error: %v", err)
	}
}
