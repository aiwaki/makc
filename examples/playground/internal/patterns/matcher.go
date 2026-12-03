// Package patterns recognizes declared cursor gestures in a stream of points.
package patterns

import (
	"fmt"
	"math"
)

const (
	MinWindow = 3
	MaxWindow = 128

	sampleCount = 24
	minSpan     = 24
	margin      = 0.015
)

const featureCount = 2 * sampleCount

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type shape [sampleCount]Point

type Template struct {
	name   string
	points shape
}

type Match struct {
	Pattern    string   `json:"pattern"`
	FirstPoint int      `json:"firstPoint"`
	LastPoint  int      `json:"lastPoint"`
	Distance   *float64 `json:"distance,omitempty"`
	Score      *float64 `json:"score,omitempty"`
}

func Compile(name string, points []Point) (Template, error) {
	if len(points) < MinWindow || len(points) > MaxWindow {
		return Template{}, fmt.Errorf("a template requires %d to %d points", MinWindow, MaxWindow)
	}
	for _, p := range points {
		if !valid(p) {
			return Template{}, fmt.Errorf("invalid template point")
		}
	}
	path, ok := normalize(points)
	if !ok {
		return Template{}, fmt.Errorf("template needs a span of at least %d coordinate units", minSpan)
	}
	return Template{name: name, points: path}, nil
}

// Matcher holds at most one window of coordinates and never modifies input.
type Matcher struct {
	templates []Template
	window    []Point
	threshold float64
	next      int
	count     int
	seen      int
	lastMatch int
}

func NewMatcher(templates []Template, window int, threshold float64) (*Matcher, error) {
	if window < MinWindow || window > MaxWindow {
		return nil, fmt.Errorf("window must be %d to %d points", MinWindow, MaxWindow)
	}
	if math.IsNaN(threshold) || threshold <= 0 || threshold >= 1 {
		return nil, fmt.Errorf("distance threshold must be between 0 and 1")
	}
	return &Matcher{
		templates: append([]Template(nil), templates...),
		window:    make([]Point, window),
		threshold: threshold,
	}, nil
}

// Reset discards a stroke in progress without resetting the point numbering.
func (m *Matcher) Reset() {
	clear(m.window)
	m.count, m.next, m.lastMatch = 0, 0, 0
}

func (m *Matcher) Finish() (Match, bool) {
	m.Reset()
	return Match{}, false
}

// Observe evaluates suffixes ending at the new point. It reports at most
// one unambiguous match per call. Adjacent matches may share an endpoint.
func (m *Matcher) Observe(p Point) (Match, bool, error) {
	if !valid(p) {
		return Match{}, false, fmt.Errorf("point %d is out of range", m.seen+1)
	}
	m.seen++
	m.window[m.next] = p
	m.next = (m.next + 1) % len(m.window)
	m.count = min(m.count+1, len(m.window))

	n := min(m.count, m.seen-max(m.lastMatch, 1)+1)
	if n < MinWindow || len(m.templates) == 0 {
		return Match{}, false, nil
	}
	var ring [MaxWindow]Point
	first := (m.next + len(m.window) - n) % len(m.window)
	for i := 0; i < n; i++ {
		ring[i] = m.window[(first+i)%len(m.window)]
	}
	type candidate struct {
		name     string
		first    int
		distance float64
	}
	best := make([]candidate, len(m.templates))
	for i := range best {
		best[i].distance = math.Inf(1)
	}
	for offset := 0; offset <= n-MinWindow; offset++ {
		path, ok := normalize(ring[offset:n])
		if !ok {
			continue
		}
		for i, template := range m.templates {
			d := distance(path, template.points)
			if d < best[i].distance {
				best[i] = candidate{template.name, m.seen - n + offset + 1, d}
			}
		}
	}
	firstMatch, second := candidate{distance: math.Inf(1)}, math.Inf(1)
	for _, match := range best {
		if match.distance < firstMatch.distance {
			second = firstMatch.distance
			firstMatch = match
		} else if match.distance < second {
			second = match.distance
		}
	}
	if firstMatch.distance > m.threshold || second-firstMatch.distance < margin {
		return Match{}, false, nil
	}
	m.lastMatch = m.seen
	return Match{Pattern: firstMatch.name, FirstPoint: firstMatch.first,
		LastPoint: m.seen, Distance: &firstMatch.distance}, true, nil
}

func valid(p Point) bool {
	const limit = 1_000_000
	return math.Abs(p.X) <= limit && math.Abs(p.Y) <= limit
}

// normalize resamples by arc length. Translation and uniform scale are
// ignored, while orientation, aspect ratio and drawing order are retained.
func normalize(points []Point) (shape, bool) {
	var out shape
	var buffer [MaxWindow]float64
	lengths := buffer[:]
	if len(points) > MaxWindow {
		lengths = make([]float64, len(points))
	}
	lo, hi := points[0], points[0]
	for i, p := range points {
		lo = Point{min(lo.X, p.X), min(lo.Y, p.Y)}
		hi = Point{max(hi.X, p.X), max(hi.Y, p.Y)}
		if i > 0 {
			prev := points[i-1]
			lengths[i] = lengths[i-1] + math.Hypot(p.X-prev.X, p.Y-prev.Y)
		}
	}
	scale := max(hi.X-lo.X, hi.Y-lo.Y)
	if scale < minSpan {
		return out, false
	}
	origin := points[0]
	last := len(points) - 1
	out[sampleCount-1] = offsetPoint(points[last], origin, scale)
	for i, segment := 1, 1; i < sampleCount-1; i++ {
		at := lengths[last] * float64(i) / float64(sampleCount-1)
		for lengths[segment] < at {
			segment++
		}
		t := (at - lengths[segment-1]) / (lengths[segment] - lengths[segment-1])
		a, b := points[segment-1], points[segment]
		out[i] = offsetPoint(Point{a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)}, origin, scale)
	}
	return out, true
}

// Features is shared by the runtime and the offline training exporter.
func Features(points []Point) ([featureCount]float64, error) {
	var out [featureCount]float64
	if len(points) < MinWindow || len(points) > 4096 {
		return out, fmt.Errorf("a training stroke requires %d to 4096 points", MinWindow)
	}
	for _, p := range points {
		if !valid(p) {
			return out, fmt.Errorf("point is out of range")
		}
	}
	s, ok := normalize(points)
	if !ok {
		return out, fmt.Errorf("stroke needs a span of at least %d coordinate units", minSpan)
	}
	for i, p := range s {
		out[2*i], out[2*i+1] = p.X, p.Y
	}
	return out, nil
}

func offsetPoint(p, origin Point, scale float64) Point {
	return Point{(p.X - origin.X) / scale, (p.Y - origin.Y) / scale}
}

func distance(a, b shape) float64 {
	var sum float64
	for i, p := range a {
		sum += math.Hypot(p.X-b[i].X, p.Y-b[i].Y)
	}
	return sum / sampleCount
}
