package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc"
)

func TestClickIgnoresApplicationProfile(t *testing.T) {
	original := makc.InstantClick
	t.Cleanup(func() { makc.InstantClick = original })
	makc.InstantClick = makc.ClickProfile{Count: 2, Hold: time.Second}
	s, plan, err := Compile([]Step{{Kind: "mouse", Button: "left", Action: "click"}})
	if err != nil || plan.Plan.EventCount != 2 || plan.Plan.PauseDuration != 0 {
		t.Fatalf("v1 click changed: %+v, %v", plan.Plan, err)
	}
	events := s.Steps[0].Mouse
	if len(events) != 2 || events[0].State != makc.Down || events[1].State != makc.Up {
		t.Fatalf("click: %+v", events)
	}
}

func TestPlaygroundExport(t *testing.T) {
	raw, err := os.ReadFile("testdata/playground.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := ReadDocument(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	s, p, err := Compile(d.Steps)
	if err != nil || p.Plan.PauseDuration != 180*time.Millisecond || p.Plan.EventCount != 7 || len(p.Plan.Steps) != 6 {
		t.Fatal(err, p)
	}
	analysis, err := ReadAnalysisScenario(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	checked, report, err := PreflightAnalysis(analysis, makc.TargetHID)
	if !errors.Is(err, makc.ErrUnsupported) || len(report.Issues) != 2 || !reflect.DeepEqual(p, checked) {
		t.Fatalf("%v %+v", err, report)
	}
	if _, err := s.Preflight(makc.TargetWindows); err != nil {
		t.Fatal(err)
	}
	result, err := SimulateVirtual(context.Background(), d.Steps, d.SimulationFault())
	if err != nil || result.Outcome != "failed" || result.FailedStep != 3 || result.Report.FailedEvent != 1 || result.Accepted != 3 || result.Released != 1 || result.Report.VirtualElapsed != 180*time.Millisecond || len(result.Held) != 0 || result.Path[len(result.Path)-1] != (PathPoint{320, 148, 1}) {
		t.Fatalf("%+v %v", result, err)
	}
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var copy Document
	if err := json.Unmarshal(data, &copy); err != nil || !reflect.DeepEqual(d, copy) {
		t.Fatalf("round trip: %v", err)
	}
}

func TestStrictStructure(t *testing.T) {
	for _, raw := range []string{
		`{"version":2,"steps":[]}`,
		`{"version":1,"steps":[],"Steps":[]}`,
		`{"version":1,"steps":[],"st\u0065ps":[]}`,
		`{"version":1,"steps":null}`,
		`{"version":1,"steps":[], "fault":{"mode":"cancel","step":0,"step":1}}`,
		`{"version":1,"steps":[], "fault":{"mode":"cancel","meta":1}}`,
		`{"version":1,"steps":[], "fault":{"mode":"bad"}}`,
		`{"version":1,"steps":[]} []`,
		"{\"version\":1,\"steps\":[{\"kind\":\"text\",\"text\":\"\xff\"}]}",
		`{"version":1,"steps":[{"kind":"text","text":"\ud800"}]}`,
	} {
		if _, err := ReadDocument(strings.NewReader(raw)); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	for _, step := range []string{
		"null", `{"kind":"move","X":0,"y":0}`, `{"kind":"key","kind":"move"}`,
		`{"kind":"move","x":null,"y":0}`, `{"kind":"pause","text":"sensitive","delayMs":0}`,
		`{"kind":"pause","delayMs":true}`, `{"kind":"text","text":"sensitive","unknown":1}`,
	} {
		raw := `{"version":1,"steps":[{"kind":"move","x":0,"y":0},` + step + `]}`
		_, err := ReadDocument(strings.NewReader(raw))
		if err == nil || DescribeError(err).Step != 1 || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("%s: %v", step, err)
		}
	}
	d, err := ReadDocument(strings.NewReader(`{"version":1,"steps":[{"kind":"text","text":"sensitive\uD83C\uDF0D\\uD800"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	trace, err := SimulateVirtual(nil, d.Steps, Fault{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(trace)
	if err != nil || bytes.Contains(data, []byte("sensitive")) {
		t.Fatal("trace disclosed text or did not encode")
	}
}

func TestProfiles(t *testing.T) {
	const source = `{"version":1,"steps":[]}`
	for _, n := range []int{MaxAnalysisScenarioBytes, MaxAnalysisScenarioBytes + 1} {
		_, err := ReadAnalysisScenario(strings.NewReader(source + strings.Repeat(" ", n-len(source))))
		if (err == nil) != (n == MaxAnalysisScenarioBytes) {
			t.Fatal(n, err)
		}
	}
	for _, n := range []int{3, 4, 64, 65, 1024, 1025} {
		raw := `{"version":1,"steps":[` + strings.Repeat(`{"kind":"pause","delayMs":5000},`, n-1) + `{"kind":"pause","delayMs":5000}]}`
		s, err := ReadAnalysisScenario(strings.NewReader(raw))
		if (err == nil) != (n <= MaxAnalysisSteps) {
			t.Fatal(n, err)
		}
		if err != nil {
			continue
		}
		plan, err := InspectAnalysis(s)
		if err != nil || plan.Plan.PauseDuration != time.Duration(n)*5*time.Second {
			t.Fatal(n, err)
		}
		_, err = ReadDocument(strings.NewReader(raw))
		if (err == nil) != (n <= MaxSteps) {
			t.Fatal(n, err)
		}
		_, err = SimulateVirtual(nil, s, Fault{})
		if (err == nil) != (n <= 3) {
			t.Fatal(n, err)
		}
	}
}

func FuzzReadDocument(f *testing.F) {
	raw, err := os.ReadFile("testdata/playground.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Add([]byte(`{"version":1,"steps":[]}`))
	f.Add([]byte(`{"version":1,"steps":[{"kind":"move","x":1,"x":2}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ReadDocument(bytes.NewReader(data))
		if err != nil {
			return
		}
		if len(data) > MaxScenarioBytes || len(d.Steps) > MaxSteps || d.Version != Version {
			t.Fatal("escaped decoder limits")
		}
		if _, err := Inspect(d.Steps); err != nil {
			return
		}
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if len(encoded) > MaxScenarioBytes {
			return
		}
		again, err := ReadDocument(bytes.NewReader(encoded))
		if err != nil || !reflect.DeepEqual(d, again) {
			t.Fatalf("round trip failed: %v", err)
		}
	})
}
