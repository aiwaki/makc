package main

import (
	"errors"
	"math"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/routeopts"
)

type checkpoint struct {
	point  patterns.Point
	delay  time.Duration
	radius float64
}

// routeMatcher checks fixed screen positions relative to the armed observation.
// Only the planned checkpoints and the current progress counters are retained.
type routeMatcher struct {
	checkpoints []checkpoint
	early, late time.Duration
	start       time.Time
	first, next int
	seen        int
	expired     bool
}

func compileRoute(steps []engine.Step, opts routeopts.Options) (*routeMatcher, error) {
	plan, err := cursorPlan(steps)
	if err != nil {
		return nil, err
	}
	route := &routeMatcher{early: opts.Early, late: opts.Late}
	var delay time.Duration
	move := 1
	for _, step := range steps {
		if step.Kind == "pause" {
			delay += time.Duration(*step.DelayMS) * time.Millisecond
			continue
		}
		p := plan.Path[move]
		move++
		c := checkpoint{point: patterns.Point{X: float64(p.X), Y: float64(p.Y)}, delay: delay, radius: opts.Radius}
		if n := len(route.checkpoints); n != 0 {
			last := &route.checkpoints[n-1]
			d := separation(c.point, last.point)
			if d == 0 {
				continue
			}
			// A single screen position must not satisfy adjacent checkpoints.
			last.radius = min(last.radius, d/3)
			c.radius = min(c.radius, d/3)
		}
		route.checkpoints = append(route.checkpoints, c)
	}
	if len(route.checkpoints) < 2 {
		return nil, errors.New("route check needs at least two distinct screen positions")
	}
	return route, nil
}

func separation(a, b patterns.Point) float64 {
	return math.Hypot(a.X-b.X, a.Y-b.Y)
}

func (r *routeMatcher) Observe(p patterns.Point) (patterns.Match, bool, error) {
	match, found := r.observeAt(time.Now(), p)
	return match, found, nil
}

func (r *routeMatcher) observeAt(now time.Time, p patterns.Point) (patterns.Match, bool) {
	if r.expired || r.next == len(r.checkpoints) {
		return patterns.Match{}, false
	}
	if r.start.IsZero() {
		r.start = now
	}
	r.seen++
	c := r.checkpoints[r.next]
	elapsed := now.Sub(r.start)
	if elapsed > c.delay+r.late {
		r.expired = true
		return patterns.Match{}, false
	}
	if elapsed < c.delay-r.early || !(separation(c.point, p) <= c.radius) {
		return patterns.Match{}, false
	}
	if r.next == 0 {
		r.first = r.seen
	}
	r.next++
	if r.next != len(r.checkpoints) {
		return patterns.Match{}, false
	}
	return patterns.Match{Pattern: "route", FirstPoint: r.first, LastPoint: r.seen}, true
}

func (*routeMatcher) Finish() (patterns.Match, bool) { return patterns.Match{}, false }
