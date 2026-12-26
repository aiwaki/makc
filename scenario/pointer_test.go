package scenario

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestRecordPointerAndReplay(t *testing.T) {
	samples := []PointerSample{
		{X: 50, Y: 40, Button: "left", Action: "down"},
		{AtMS: 110, X: 75, Y: 45},
		{AtMS: 110, X: 75, Y: 45},
		{AtMS: 15000, X: 80, Y: 60, Button: "left", Action: "up"},
	}
	doc, err := RecordPointer(samples)
	if err != nil {
		t.Fatal(err)
	}
	samples[0].X = 1000
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := ReadDocument(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	trace, err := SimulateVirtual(nil, replay.Steps, replay.SimulationFault())
	if err != nil || trace.Outcome != "completed" || trace.Report.VirtualElapsed != 15*time.Second || trace.Accepted != 5 || len(trace.Held) != 0 || trace.Path[1].X != 50 || trace.Path[3].Y != 60 {
		t.Fatalf("%v: %+v", err, trace)
	}
}

func TestRecordPointerRejectsIncompleteTake(t *testing.T) {
	down := PointerSample{Button: "left", Action: "down"}
	up := PointerSample{Button: "left", Action: "up"}
	large := make([]PointerSample, MaxSteps)
	for i := range large {
		large[i] = PointerSample{AtMS: i, X: i}
	}
	for _, samples := range [][]PointerSample{
		nil, make([]PointerSample, MaxSteps+1), large,
		{down}, {up}, {down, down, up}, {{AtMS: -1}}, {{AtMS: 15001}}, {{AtMS: 24}, {AtMS: 21}}, {{X: 10001}}, {{Y: -10001}}, {{Action: "click"}}, {{Button: "invalid", Action: "down"}},
	} {
		if doc, err := RecordPointer(samples); err == nil || doc.Steps != nil {
			t.Fatalf("returned replay for invalid input: %+v, %v", doc, err)
		}
	}
}
