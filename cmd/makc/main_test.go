package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectPlaygroundExport(t *testing.T) {
	const exported = `{
		"version": 1,
		"steps": [
			{"kind":"move","relative":false,"x":320,"y":148},
			{"kind":"move","relative":true,"x":160,"y":105},
			{"kind":"pause","delayMs":5000},
			{"kind":"key","key":"a","action":"down"},
			{"kind":"text","text":"private sample"}
		],
		"fault": {"mode":"cancel","step":3,"accepted":0}
	}`
	path := filepath.Join(t.TempDir(), "makc-scenario.json")
	if err := os.WriteFile(path, []byte(exported), 0600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := run([]string{"inspect", path}, strings.NewReader("unused"), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"Dry run: 5 steps, 4 input events, 5s programmed pauses",
		"03  pause   events: 0, pause 5s",
		"Requirements: absolute-move, relative-move, keys, unicode-text",
		"Pointer preview: (0, 0) -> (480, 253)",
		"Warning at step 4: unmatched-press",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("missing %q in:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "private sample") || strings.Contains(out.String(), "cancel") {
		t.Fatalf("plan contains text or fault metadata:\n%s", out.String())
	}
}

func TestInspectRejectsInvalidInput(t *testing.T) {
	many := strings.Repeat(`{"kind":"pause","delayMs":0},`, 1024)
	for _, tt := range []struct {
		name, input, want string
	}{
		{"version", `{"version":2,"steps":[]}`, "version 1"},
		{"null steps", `{"version":1,"steps":null}`, "steps array"},
		{"trailing data", `{"version":1,"steps":[]} {}`, "unexpected data"},
		{"unknown field", `{"version":1,"steps":[{"kind":"move","z":1}]}`, `step 1: json: unknown field "z"`},
		{"malformed step", `{"version":1,"steps":[{"kind":"pause","delayMs":"180"}]}`, "step 1: json: cannot unmarshal"},
		{"invalid step", `{"version":1,"steps":[{"kind":"pause","delayMs":0},{"kind":"move","x":2}]}`, "step 2: Enter integer"},
		{"too many steps", `{"version":1,"steps":[` + many + `{"kind":"pause","delayMs":0}]}`, "no more than 1024 steps"},
		{"too large", strings.Repeat(" ", 1024*1024+1), "exceeds 1024 KiB"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			err := run([]string{"inspect", "-"}, strings.NewReader(tt.input), &out, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) || out.Len() != 0 {
				t.Fatalf("got error %v and output %q, want %q and no output", err, out.String(), tt.want)
			}
		})
	}
}

func TestInspectPlansLongScenariosWithoutWaiting(t *testing.T) {
	const n = 1024
	source := `{"version":1,"steps":[` + strings.Repeat(`{"kind":"pause","delayMs":5000},`, n-1) +
		`{"kind":"pause","delayMs":5000}]}`
	var out strings.Builder
	if err := run([]string{"inspect", "-"}, strings.NewReader(source), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "Dry run: 1024 steps, 0 input events, 1h25m20s programmed pauses\n") ||
		!strings.Contains(out.String(), "1024  pause") {
		t.Errorf("unexpected plan: %.160s", out.String())
	}
}

func TestInspectHasNoExecutionOption(t *testing.T) {
	if err := run([]string{"inspect", "--execute", "-"}, strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Fatal("unexpected execution option")
	}
}

func TestHeadlessCommands(t *testing.T) {
	t.Setenv("DISPLAY", "private-display-address")
	for _, tt := range []struct {
		args  []string
		want  string
		fails bool
	}{
		{[]string{"doctor", "-json"}, `"headlessRecovery":true`, false},
		{[]string{"simulate", "../../scenario/testdata/playground.json"}, "Accepted: 3; recovery releases: 1; remaining holds: 0", false},
		{[]string{"inspect", "-target", "hid", "-json", "../../scenario/testdata/playground.json"}, `"step":1,"event":0`, true},
		{[]string{"inspect", "-target", "test", "../../scenario/testdata/playground.json"}, "Target test: 0 incompatibilities", false},
		{[]string{"run", "-"}, "", true},
	} {
		var out strings.Builder
		err := run(tt.args, strings.NewReader(`{"version":1,"steps":[{"kind":"text","text":"private-text"}]}`), &out, io.Discard)
		if (err != nil) != tt.fails || !strings.Contains(out.String(), tt.want) || strings.Contains(out.String(), "private-") {
			t.Errorf("%v: %s (%v)", tt.args, out.String(), err)
		}
		if strings.Contains(strings.Join(tt.args, " "), "-json") && !json.Valid([]byte(out.String())) {
			t.Errorf("not JSON: %v", tt.args)
		}
	}
}

func TestSimulationJSON(t *testing.T) {
	for _, tt := range []struct {
		path, outcome                   string
		step, event, accepted, released int
	}{
		{"-", "completed", -1, -1, 1, 0},
		{"../../scenario/testdata/playground.json", "failed", 3, 1, 3, 1},
	} {
		var out strings.Builder
		input := strings.NewReader(`{"version":1,"steps":[{"kind":"text","text":"private-text"}]}`)
		if err := run([]string{"simulate", "-json", tt.path}, input, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		var got struct {
			Outcome  string                                `json:"outcome"`
			Accepted int                                   `json:"accepted"`
			Released int                                   `json:"released"`
			Report   struct{ FailedStep, FailedEvent int } `json:"report"`
		}
		if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
			t.Fatal(err)
		}
		if got.Outcome != tt.outcome || got.Report.FailedStep != tt.step || got.Report.FailedEvent != tt.event ||
			got.Accepted != tt.accepted || got.Released != tt.released || strings.Contains(out.String(), "private-text") {
			t.Errorf("%s: unexpected simulation: %+v", tt.path, got)
		}
	}
}
