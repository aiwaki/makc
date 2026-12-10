package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPressCapabilityIsCurrentSessionBoundAndSingleUse(t *testing.T) {
	now := time.Now()
	owner, otherOwner := new(mcp.ServerSession), new(mcp.ServerSession)
	const ref = "ref"
	state := observations{latest: &snapshot{
		owner: owner, id: "latest", expires: now.Add(time.Second),
		elements: map[string]elementAction{ref: {id: "the-button", kind: actionPress}},
		binding:  nativeAction{WindowID: 45, StartedAt: 123, Fingerprint: "fingerprint"},
	}}
	for _, tt := range []struct {
		owner *mcp.ServerSession
		input actionRef
		at    time.Time
	}{
		{owner, actionRef{"previous", ref}, now},
		{otherOwner, actionRef{"latest", ref}, now},
		{owner, actionRef{"latest", "forged"}, now},
		{owner, actionRef{"latest", ref}, state.latest.expires},
	} {
		if _, err := state.take(tt.owner, tt.input, actionPress, tt.at); err == nil {
			t.Fatalf("unexpected capability accepted: %+v", tt)
		}
	}
	input := actionRef{"latest", ref}
	if _, err := state.take(owner, input, actionSetText, now); err == nil {
		t.Fatal("press reference allowed a text replacement")
	}
	binding, err := state.take(owner, input, actionPress, now)
	if err != nil || binding.WindowID != 45 || binding.StartedAt != 123 ||
		binding.Fingerprint != "fingerprint" || binding.ElementID != "the-button" {
		t.Fatalf("incorrect native press binding: %+v, %v", binding, err)
	}
	if _, err := state.take(owner, input, actionPress, now); err == nil {
		t.Fatal("duplicate press accepted")
	}
}

func TestLivePreviewPress(t *testing.T) {
	f := startLiveFixture(t, "makc Native Preview", "makc-native-preview",
		`[{"kind":"pause","step":1,"delayMs":200},{"kind":"move","step":2,"x":150,"y":100}]`, "--allow-press")
	first := f.ready("Run in test window", actionPress)
	out := f.readySnapshot("Run in test window", actionPress)
	second := findRef(out, "Run in test window", actionPress)
	if second.Ref == "" || second.SnapshotID == first.SnapshotID || second.Ref == first.Ref {
		t.Fatal("next observation did not replace the first snapshot")
	}
	expectStale(t, f.call("makc_press", first))
	bad, err := json.Marshal(nativeAction{WindowID: out.WindowID, StartedAt: out.StartedAt,
		Fingerprint: strings.Repeat("0", 64), ElementID: "makc.preview.run", ExpiresAtMS: time.Now().Add(time.Second * 10).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.scope.callHelper(f.ctx, "--press", bad); err == nil || !strings.Contains(err.Error(), "window or target changed") {
		t.Fatalf("native helper accepted a mismatched fingerprint: %v", err)
	}
	var receipt actionReceipt
	r := f.call("makc_press", second)
	if r.IsError {
		t.Fatalf("press rejected: %s", r.Content[0].(*mcp.TextContent).Text)
	}
	parseResult(t, r, &receipt)
	if receipt.Outcome != "accepted" {
		t.Fatalf("press outcome: %s", receipt.Outcome)
	}
	expectStale(t, f.call("makc_press", second))
	f.waitForLabel("Completed")
	t.Log("verified that the selected preview ran to completion")
}

func TestLiveFocusLossRejectsPress(t *testing.T) {
	first := startLiveFixture(t, "makc Text Fixture", "makc-text-fixture", "", "--allow-press")
	ref := first.ready("Confirm value", actionPress)
	other := startLiveFixture(t, "makc Native Preview", "makc-native-preview",
		`[{"kind":"move","step":1,"x":150,"y":100}]`, "--allow-press")
	other.ready("Run in test window", actionPress)

	result := first.call("makc_press", ref)
	if !result.IsError || len(result.Content) != 1 ||
		!strings.Contains(result.Content[0].(*mcp.TextContent).Text, "does not have foreground keyboard focus") {
		t.Fatalf("expected a foreground focus rejection, got %+v", result)
	}
	expectStale(t, first.call("makc_press", ref))
	first.ready("Confirm value", actionPress)
	first.waitForLabel("Ready", "Confirmed exact value", "Confirmed wrong value")
	t.Log("verified that a press was rejected after focus moved to another fixture, and the original window did not change")
}

func parseResult(t *testing.T, r *mcp.CallToolResult, into any) {
	t.Helper()
	raw, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func expectStale(t *testing.T, r *mcp.CallToolResult) {
	t.Helper()
	if !r.IsError || len(r.Content) != 1 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "snapshot is not current") {
		t.Fatalf("expected rejection of an old snapshot: %+v", r)
	}
}
