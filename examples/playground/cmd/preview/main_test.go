package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
)

func TestPrepareLocalPreview(t *testing.T) {
	const exported = `{
		"version": 1,
		"steps": [
			{"kind":"move","x":120,"y":90},
			{"kind":"move","relative":true,"x":20,"y":-10},
			{"kind":"pause","delayMs":200},
			{"kind":"mouse","button":"left","action":"click"},
			{"kind":"key","key":"a","action":"tap"},
			{"kind":"text","text":"Local preview"},
			{"kind":"scroll","axis":"horizontal","delta":-120}
		],
		"fault": {"mode":"cancel","step":3,"accepted":0}
	}`
	var output strings.Builder
	if err := prepare(strings.NewReader(exported), &output); err != nil {
		t.Fatal(err)
	}
	var got []engine.PreviewEvent
	if err := json.Unmarshal([]byte(output.String()), &got); err != nil {
		t.Fatal(err)
	}
	want := []engine.PreviewEvent{
		{Step: 1, Kind: "move", X: 120, Y: 90},
		{Step: 2, Kind: "move", X: 140, Y: 80},
		{Step: 3, Kind: "pause", DelayMS: 200},
		{Step: 4, Kind: "button", Name: "left", State: "down"},
		{Step: 4, Kind: "button", Name: "left", State: "up"},
		{Step: 5, Kind: "key", Name: "a", State: "down"},
		{Step: 5, Kind: "key", Name: "a", State: "up"},
		{Step: 6, Kind: "text", Name: "Local preview"},
		{Step: 7, Kind: "scroll", Name: "horizontal", Delta: -120},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPrepareRejectsInvalidScenarioBeforeOutput(t *testing.T) {
	var out strings.Builder
	err := prepare(strings.NewReader(`{
		"version": 1,
		"steps": [{"kind":"key","key":"a","action":"tap"},{"kind":"pause","delayMs":5001}]
	}`), &out)
	if err == nil || !strings.Contains(err.Error(), "step 2:") || out.Len() != 0 {
		t.Fatalf("got error %v and output %q", err, out.String())
	}
}
