package engine

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestReadDocumentKeepsFaultSeparateFromNativePlan(t *testing.T) {
	const exported = `{"version":1,"steps":[{"kind":"mouse","button":"left","action":"click"}],"fault":{"mode":"partial","step":0,"accepted":1}}`
	document, err := ReadDocument(strings.NewReader(exported))
	if err != nil {
		t.Fatal(err)
	}
	var fault Fault
	if err := json.Unmarshal(document.Fault, &fault); err != nil {
		t.Fatal(err)
	}
	if fault != (Fault{Mode: "partial", Step: 0, Accepted: 1}) {
		t.Fatalf("fault = %+v", fault)
	}

	steps, err := ReadScenario(strings.NewReader(exported))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(steps, document.Steps) {
		t.Fatalf("native steps differ from the editor: %+v", steps)
	}
	plan, err := Inspect(steps)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Plan.EventCount != 2 {
		t.Fatalf("fault changed the native plan: %+v", plan.Plan)
	}
}

func TestReadDocumentRejectsAnOversizedFile(t *testing.T) {
	source := `{"version":1,"steps":[]}`
	padded := source + strings.Repeat(" ", MaxScenarioBytes-len(source))
	if _, err := ReadDocument(strings.NewReader(padded)); err != nil {
		t.Fatalf("rejected file at the byte limit: %v", err)
	}
	if _, err := ReadDocument(strings.NewReader(padded + " ")); err == nil || !strings.Contains(err.Error(), "exceeds 64 KiB") {
		t.Fatalf("file over the byte limit: %v", err)
	}
}
