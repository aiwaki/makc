package patterns

import (
	"bytes"
	"encoding/json"
	"testing"
)

func testModel() *Model {
	down := make([]float64, featureCount)
	up := make([]float64, featureCount)
	down[featureCount-1], up[featureCount-1] = 1, -1
	return &Model{
		Format: modelFormat, Labels: []string{"down", "other", "up"},
		HiddenWeights: [][]float64{down, up}, HiddenBias: []float64{0, 0},
		OutputWeights: [][]float64{{12, 0}, {0, 0}, {0, 12}}, OutputBias: []float64{0, 3, 0},
		Threshold: 0.8, Margin: 0.1,
	}
}

func TestModelReadsWeightsAndRecognizesOnlyCompletedStroke(t *testing.T) {
	raw, err := json.Marshal(testModel())
	if err != nil {
		t.Fatal(err)
	}
	model, err := ReadModel(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewLearnedMatcher(model, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Point{{0, 0}, {80, 0}, {80, 60}} {
		if got, ok, err := m.Observe(p); ok || err != nil {
			t.Fatalf("premature match %+v, %v", got, err)
		}
	}
	got, ok := m.Finish()
	if !ok || got.Pattern != "down" || got.FirstPoint != 1 || got.LastPoint != 3 ||
		got.Score == nil || *got.Score < 0.99 || got.Distance != nil {
		t.Fatalf("unexpected match %+v, ok=%t", got, ok)
	}
	if len(m.window) != 0 || m.window[:cap(m.window)][0] != (Point{}) {
		t.Fatal("completed stroke retained coordinates")
	}
	for _, p := range []Point{{0, 0}, {40, 0}, {80, 0}} {
		if _, _, err := m.Observe(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := m.Finish(); ok {
		t.Fatal("reported an other stroke as a gesture")
	}
}

func TestModelRejectsOverflowAndMalformedWeights(t *testing.T) {
	model := testModel()
	m, err := NewLearnedMatcher(model, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []Point{{0, 0}, {80, 0}, {80, 60}, {80, 61}} {
		if _, _, err := m.Observe(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := m.Finish(); ok {
		t.Fatal("recognized an oversized stroke from incomplete coordinates")
	}
	model.HiddenWeights[0] = nil
	raw, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadModel(bytes.NewReader(raw)); err == nil {
		t.Fatal("accepted malformed weights")
	}
}
