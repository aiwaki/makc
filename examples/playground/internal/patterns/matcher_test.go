package patterns

import (
	"math"
	"testing"
)

func TestObserveMatchesTranslatedResampledCorner(t *testing.T) {
	m := cornerMatcher(t, 12)
	points := []Point{{20, 50}, {50, 50}, {120, 50}, {120, 90}, {120, 125}}
	for i, point := range points {
		got, ok, err := m.Observe(point)
		if err != nil || ok != (i == len(points)-1) {
			t.Fatalf("point %d: match=%+v, ok=%t, err=%v", i+1, got, ok, err)
		}
		if ok && (got.Pattern != "corner" || got.FirstPoint != 1 || got.LastPoint != 5 ||
			got.Distance == nil || *got.Distance > 1e-10) {
			t.Fatalf("unexpected match: %+v", got)
		}
	}
}

func TestObserveRejectsUnrelatedMotion(t *testing.T) {
	for _, path := range [][]Point{
		{{80, 60}, {80, 0}, {0, 0}},
		{{0, 0}, {40, 0}, {80, 0}, {120, 0}},
		{{0, 0}, {1, 0}, {1, 1}},
		{{0, 0}, {80, 0}, {80, -60}},
	} {
		m := cornerMatcher(t, 12)
		for _, point := range path {
			if got, ok, err := m.Observe(point); ok || err != nil {
				t.Fatalf("unexpected result %+v, %v for %+v", got, err, path)
			}
		}
	}
}

func TestObserveCanStartNewGestureAtPreviousEndpoint(t *testing.T) {
	m := cornerMatcher(t, 4)
	var matches []Match
	for _, point := range []Point{{0, 0}, {80, 0}, {80, 60}, {160, 60}, {160, 120}} {
		got, ok, err := m.Observe(point)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			matches = append(matches, got)
		}
	}
	if len(matches) != 2 || matches[0].FirstPoint != 1 || matches[0].LastPoint != 3 ||
		matches[1].FirstPoint != 3 || matches[1].LastPoint != 5 {
		t.Fatalf("unexpected matches: %+v", matches)
	}
}

func TestObserveDoesNotUseEvictedPoints(t *testing.T) {
	m := cornerMatcher(t, 3)
	for _, point := range []Point{{0, 0}, {20, 0}, {60, 0}, {80, 0}, {80, 60}} {
		if got, ok, err := m.Observe(point); ok || err != nil {
			t.Fatalf("recognized from outside the window: %+v, %v", got, err)
		}
	}
	if len(m.window) != 3 || m.count != 3 {
		t.Fatalf("window grew: %+v", m)
	}
}

func TestResetDiscardsThePreviousStroke(t *testing.T) {
	m := cornerMatcher(t, 4)
	for _, p := range []Point{{0, 0}, {80, 0}} {
		if _, ok, err := m.Observe(p); ok || err != nil {
			t.Fatalf("unexpected match before reset, error=%v", err)
		}
	}
	m.Reset()
	if got, ok, err := m.Observe(Point{80, 60}); ok || err != nil {
		t.Fatalf("matched a discarded stroke: %+v, %v", got, err)
	}
}

func TestObserveAbstainsWhenTemplatesAreIndistinguishable(t *testing.T) {
	points := []Point{{0, 0}, {80, 0}, {80, 60}}
	a, err := Compile("a", points)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Compile("b", points)
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMatcher([]Template{a, b}, 3, 0.075)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range points {
		if got, ok, err := m.Observe(p); ok || err != nil {
			t.Fatalf("ambiguous point produced %+v, %v", got, err)
		}
	}
}

func TestRejectInvalidCoordinates(t *testing.T) {
	m := cornerMatcher(t, 4)
	if _, _, err := m.Observe(Point{math.NaN(), 10}); err == nil {
		t.Fatal("accepted NaN")
	}
}

func cornerMatcher(t *testing.T, window int) *Matcher {
	t.Helper()
	p, err := Compile("corner", []Point{{0, 0}, {80, 0}, {80, 60}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewMatcher([]Template{p}, window, 0.04)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
