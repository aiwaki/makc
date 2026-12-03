package patterns

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
)

const (
	modelFormat      = "makc-gesture-mlp-v1"
	turnModelFormat  = "makc-gesture-mlp-turns-v1"
	turnFeatureCount = featureCount + (4*(sampleCount-1) - 2) + (4*(sampleCount-3) - 2)
	maxHidden        = 64
	maxLabels        = 17
	maxModelBytes    = 512 * 1024
)

// Model contains only finite numerical weights for a single hidden ReLU layer.
type Model struct {
	Format        string      `json:"format"`
	Labels        []string    `json:"labels"`
	HiddenWeights [][]float64 `json:"hiddenWeights"`
	HiddenBias    []float64   `json:"hiddenBias"`
	OutputWeights [][]float64 `json:"outputWeights"`
	OutputBias    []float64   `json:"outputBias"`
	Threshold     float64     `json:"threshold"`
	Margin        float64     `json:"margin"`
}

func ReadModel(input io.Reader) (*Model, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxModelBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxModelBytes {
		return nil, fmt.Errorf("model exceeds 512 KiB")
	}
	var model Model
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&model); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after model")
	}
	if err := model.validate(); err != nil {
		return nil, err
	}
	return &model, nil
}

func (m *Model) validate() error {
	width := featureCount
	switch m.Format {
	case modelFormat:
	case turnModelFormat:
		width = turnFeatureCount
	default:
		return fmt.Errorf("unsupported model format %q", m.Format)
	}
	if len(m.Labels) < 3 || len(m.Labels) > maxLabels ||
		len(m.HiddenBias) == 0 || len(m.HiddenBias) > maxHidden ||
		m.Threshold < 0 || m.Threshold > 1 || m.Margin <= 0 || m.Margin > 1 {
		return fmt.Errorf("invalid model format, dimensions, or rejection settings")
	}
	seen := make(map[string]bool)
	for _, name := range m.Labels {
		if len(name) == 0 || len(name) > 64 || seen[name] {
			return fmt.Errorf("empty, oversized, or repeated model label")
		}
		seen[name] = true
	}
	if !seen["other"] {
		return fmt.Errorf("model must include an other class")
	}
	if !validLayer(m.HiddenWeights, m.HiddenBias, width, len(m.HiddenBias)) ||
		!validLayer(m.OutputWeights, m.OutputBias, len(m.HiddenBias), len(m.Labels)) {
		return fmt.Errorf("invalid model weights or bias dimensions")
	}
	return nil
}

func validLayer(weights [][]float64, bias []float64, input, output int) bool {
	if len(weights) != output || len(bias) != output {
		return false
	}
	for i, row := range weights {
		if len(row) != input || !(math.Abs(bias[i]) <= 1e6) {
			return false
		}
		for _, x := range row {
			if !(math.Abs(x) <= 1e6) {
				return false
			}
		}
	}
	return true
}

func (m *Model) classify(features [featureCount]float64) (name string, score float64, ok bool) {
	input := features[:]
	var expanded [turnFeatureCount]float64
	if m.Format == turnModelFormat {
		expanded = turnFeatures(features)
		input = expanded[:]
	}
	var hidden [maxHidden]float64
	for i, row := range m.HiddenWeights {
		hidden[i] = max(0, dot(row, input, m.HiddenBias[i]))
	}
	var logits [maxLabels]float64
	best, second := math.Inf(-1), math.Inf(-1)
	index := 0
	for i, row := range m.OutputWeights {
		value := dot(row, hidden[:], m.OutputBias[i])
		logits[i] = value
		if value > best {
			second, best, index = best, value, i
		} else if value > second {
			second = value
		}
	}
	var sum float64
	for _, value := range logits[:len(m.Labels)] {
		sum += math.Exp(value - best)
	}
	score = 1 / sum
	return m.Labels[index], score, m.Labels[index] != "other" &&
		score >= m.Threshold && score-math.Exp(second-best)/sum >= m.Margin
}

// turnFeatures must keep the same channel order as temporal_channels in the
// trainer. It uses only coordinates from the completed stroke.
func turnFeatures(p [featureCount]float64) (features [turnFeatureCount]float64) {
	at := copy(features[:], p[:])
	for _, step := range []int{1, 3} {
		var scratch [sampleCount - 1]Point
		tangents := scratch[:sampleCount-step]
		for i := range tangents {
			dx, dy := p[2*(i+step)]-p[2*i], p[2*(i+step)+1]-p[2*i+1]
			length := max(math.Hypot(dx, dy), 1e-8)
			tangents[i] = Point{dx / length, dy / length}
			features[at], features[at+1] = tangents[i].X, tangents[i].Y
			at += 2
		}
		for i, b := range tangents[1:] {
			a := tangents[i]
			features[at] = a.X*b.Y - a.Y*b.X
			at++
		}
		for i, b := range tangents[1:] {
			a := tangents[i]
			features[at] = a.X*b.X + a.Y*b.Y
			at++
		}
	}
	return features
}

func dot(weights, input []float64, bias float64) float64 {
	for i, weight := range weights {
		bias += weight * input[i]
	}
	return bias
}

// LearnedMatcher evaluates a completed short stroke instead of guessing at
// multiple overlapping prefixes. Oversized strokes are left unclassified.
type LearnedMatcher struct {
	model    *Model
	window   []Point
	seen     int
	overflow bool
}

func NewLearnedMatcher(model *Model, window int) (*LearnedMatcher, error) {
	if window < MinWindow || window > MaxWindow {
		return nil, fmt.Errorf("window must be %d to %d points", MinWindow, MaxWindow)
	}
	return &LearnedMatcher{model: model, window: make([]Point, 0, window)}, nil
}

func (m *LearnedMatcher) Observe(p Point) (Match, bool, error) {
	if !valid(p) {
		return Match{}, false, fmt.Errorf("point %d is out of range", m.seen+1)
	}
	m.seen++
	if len(m.window) == cap(m.window) {
		m.overflow = true
	} else {
		m.window = append(m.window, p)
	}
	return Match{}, false, nil
}

func (m *LearnedMatcher) Finish() (Match, bool) {
	defer func() {
		clear(m.window)
		m.window = m.window[:0]
		m.overflow = false
	}()
	if m.overflow {
		return Match{}, false
	}
	features, err := Features(m.window)
	if err != nil {
		return Match{}, false
	}
	name, score, ok := m.model.classify(features)
	return Match{Pattern: name, Score: &score,
		FirstPoint: m.seen - len(m.window) + 1, LastPoint: m.seen}, ok
}
