package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

func TestCommandReportsMatchBeforeStreamCloses(t *testing.T) {
	fixture := filepath.Join("..", "..", "testdata", "corner.json")
	got := matchBeforeEOF(t, "corner="+fixture)
	if got.Pattern != "corner" || got.FirstPoint != 1 || got.LastPoint != 3 || got.Distance == nil {
		t.Fatalf("unexpected match: %+v", got)
	}
}

func TestLearnedCommandFinishesOnIdleWithoutClosingStream(t *testing.T) {
	file := filepath.Join(t.TempDir(), "model.json")
	model := patterns.Model{
		Format: "makc-gesture-mlp-v1", Labels: []string{"corner", "line", "other"},
		HiddenWeights: [][]float64{make([]float64, 48)}, HiddenBias: []float64{0},
		OutputWeights: [][]float64{{0}, {0}, {0}}, OutputBias: []float64{10, 0, 0},
		Threshold: 0.9, Margin: 0.1,
	}
	data, err := json.Marshal(model)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	got := matchBeforeEOF(t, "-model", file, "-idle", "30ms")
	if got.Pattern != "corner" || got.FirstPoint != 1 || got.LastPoint != 3 || got.Score == nil {
		t.Fatalf("unexpected learned match: %+v", got)
	}
}

func matchBeforeEOF(t *testing.T, args ...string) patterns.Match {
	t.Helper()
	in, producer := io.Pipe()
	defer in.Close()
	defer producer.Close()
	out, writer := io.Pipe()
	defer out.Close()
	done := make(chan error, 1)
	go func() {
		err := run(args, in, writer)
		writer.CloseWithError(err)
		done <- err
	}()
	sent := make(chan error, 1)
	go func() {
		_, err := io.WriteString(producer, "{\"x\":40,\"y\":20}\n{\"x\":120,\"y\":20}\n{\"x\":120,\"y\":80}\n")
		sent <- err
	}()
	type result struct {
		match patterns.Match
		err   error
	}
	resultCh := make(chan result, 1)
	go func() {
		var got patterns.Match
		err := json.NewDecoder(out).Decode(&got)
		resultCh <- result{got, err}
	}()
	var match patterns.Match
	select {
	case got := <-resultCh:
		if got.err != nil {
			t.Fatalf("unexpected result: %+v", got)
		}
		match = got.match
	case <-time.After(3 * time.Second):
		t.Fatal("no match while the observation stream was still open")
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	producer.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("matcher did not exit after EOF")
	}
	return match
}

func TestRejectsMissingCoordinate(t *testing.T) {
	matcher, err := patterns.NewMatcher(nil, 3, 0.1)
	if err != nil {
		t.Fatal(err)
	}
	err = stream(strings.NewReader("{\"x\":0}\n"), io.Discard, matcher)
	if err == nil || !strings.Contains(err.Error(), "requires x and y") {
		t.Fatalf("got %v", err)
	}
}

func TestCursorTemplateRejectsKeys(t *testing.T) {
	_, err := compile("key", []engine.Step{{Kind: "key", Key: "a", Action: "tap"}})
	if err == nil || !strings.Contains(err.Error(), "step 1:") {
		t.Fatalf("got %v", err)
	}
}

func TestFollowCursorAnnouncesAfterReadingCoordinates(t *testing.T) {
	m, err := patterns.NewMatcher(nil, 3, 0.1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out strings.Builder
	first := errors.New("cursor unavailable")
	if err := followCursor(ctx, &out, m, time.Second, true, "", func() (patterns.Point, error) {
		return patterns.Point{}, first
	}); !errors.Is(err, first) || out.Len() != 0 {
		t.Fatalf("failed cursor read announced readiness: %v, %q", err, out.String())
	}
	if err := followCursor(ctx, &out, m, time.Second, true, "", func() (patterns.Point, error) {
		cancel()
		return patterns.Point{X: 24, Y: 40}, nil
	}); err != nil || strings.TrimSpace(out.String()) != patterns.ReadyLine {
		t.Fatalf("successful cursor read did not announce readiness: %v, %q", err, out.String())
	}
}

type recordingDetector struct{ points []patterns.Point }

func (d *recordingDetector) Observe(p patterns.Point) (patterns.Match, bool, error) {
	d.points = append(d.points, p)
	return patterns.Match{}, false, nil
}

func (*recordingDetector) Finish() (patterns.Match, bool) { return patterns.Match{}, false }

func TestGatedCursorDiscardsReadinessPosition(t *testing.T) {
	gate := replaygate.Dir(t.TempDir())
	if err := gate.Notify(replaygate.Arm); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	detector := new(recordingDetector)
	var out strings.Builder
	const x = 81
	calls := 0
	err := followCursor(ctx, &out, detector, time.Second, true, gate, func() (patterns.Point, error) {
		calls++
		if calls == 1 {
			return patterns.Point{X: 9}, nil
		}
		cancel()
		return patterns.Point{X: x}, nil
	})
	if err != nil || len(detector.points) != 1 || detector.points[0].X != x ||
		strings.TrimSpace(out.String()) != patterns.ReadyLine+"\n"+patterns.ArmedLine {
		t.Fatalf("gated cursor consumed pre-arm data: %+v, %q, %v", detector.points, out.String(), err)
	}
}

func TestExportFeaturesPreservesOnlyExplicitLabelsAndNormalizedPoints(t *testing.T) {
	in := strings.NewReader(`{"label":"corner","session":"pilot","points":[{"x":0,"y":0},{"x":80,"y":0},{"x":80,"y":60}]}` + "\n")
	var output strings.Builder
	if err := exportFeatures(in, &output); err != nil {
		t.Fatal(err)
	}
	var row struct {
		Session  string    `json:"session"`
		Label    string    `json:"label"`
		Features []float64 `json:"features"`
	}
	if err := json.Unmarshal([]byte(output.String()), &row); err != nil {
		t.Fatal(err)
	}
	if row.Session != "pilot" || row.Label != "corner" || len(row.Features) != 48 ||
		row.Features[46] != 1 || row.Features[47] != 0.75 {
		t.Fatalf("unexpected features: %+v", row)
	}
}
