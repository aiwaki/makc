package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fixtureText = "Cafe\u0301 \u03bb \U0001f680"

func TestSetTextFailureBoundaries(t *testing.T) {
	for _, tt := range []struct {
		name, raw, message, outcome string
		err                         error
	}{
		{name: "before dispatch", raw: `{"outcome":"not_sent"}`, message: "text was not sent"},
		{name: "timeout", err: context.DeadlineExceeded, message: "no confirmed action result"},
		{name: "transport error wins", raw: `{"outcome":"not_sent"}`, err: context.Canceled, message: "no confirmed action result"},
		{name: "invalid receipt", raw: `{"outcome":"not_sent","position":1}`, message: "invalid native scroll position"},
		{name: "provider threw", raw: `{"outcome":"unknown"}`, outcome: "unknown"},
		{name: "readback failed", raw: `{"outcome":"unverified"}`, outcome: "unverified"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			owner := new(mcp.ServerSession)
			state := observations{gate: make(chan struct{}, 1), check: stableSession, latest: &snapshot{
				id: "snapshot", owner: owner, expires: time.Now().Add(time.Minute),
				elements: map[string]elementAction{"field": {id: "edit", kind: actionSetText}},
			}}
			calls := 0
			dispatch := func(_ context.Context, mode string, _ []byte) ([]byte, error) {
				calls++
				if mode != "--set-text" {
					t.Fatalf("unexpected command %s", mode)
				}
				return []byte(tt.raw), tt.err
			}
			run := func() (actionReceipt, error) {
				text := fixtureText
				_, receipt, err := state.runAction(t.Context(), dispatch, owner, actionRef{"snapshot", "field"}, actionSetText, actionPayload{Text: &text})
				return receipt, err
			}
			got, err := run()
			if tt.message != "" {
				if err == nil || !strings.Contains(err.Error(), tt.message) || strings.Contains(err.Error(), fixtureText) || (tt.err != nil && !errors.Is(err, tt.err)) {
					t.Fatalf("unexpected rejection: %v", err)
				}
			} else if err != nil || got.Outcome != tt.outcome || got.NextTool != "makc_observe" {
				t.Fatalf("unexpected receipt: %+v (%v)", got, err)
			}
			if _, err := run(); err == nil || !strings.Contains(err.Error(), "snapshot is not current") || calls != 1 {
				t.Fatalf("consumed text ref was replayed: %v, calls=%d", err, calls)
			}
		})
	}
}

func TestSetTextRejectsInvalidUTF8(t *testing.T) {
	raw := []byte(`{"snapshot_id":"id","ref":"ref","text":"` + "\xff" + `"}`)
	if err := validateTextArguments(raw); err == nil || !strings.Contains(err.Error(), "Unicode") {
		t.Fatalf("invalid UTF-8 was not rejected: %v", err)
	}
}

func TestSetTextScopeAndArguments(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	server := newServer(&windowScope{pid: 123, title: "Test", helper: "must-not-run"}, actionOptions{setText: true}, nil)
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "scope-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 2 || list.Tools[0].Name != "makc_observe" || list.Tools[1].Name != "makc_set_text" {
		t.Fatalf("unexpected tool catalog: %v (%v)", list, err)
	}
	for _, tt := range []struct {
		args string
		want string
	}{
		{`{"snapshot_id":"id","ref":"ref"}`, "required"},
		{`{"snapshot_id":"id","ref":"ref","text":null}`, "string"},
		{`{"snapshot_id":"id","ref":"ref","text":["private-marker"]}`, "string"},
		{`{"snapshot_id":"id","ref":"ref","text":{"value":"private-marker"}}`, "string"},
		{`{"snapshot_id":"id","ref":"ref","text":8276304}`, "string"},
		{`{"snapshot_id":"id","ref":"ref","text":"private-marker","private-marker":true}`, "additional properties"},
		{`{"snapshot_id":"id","ref":"ref","text":"private-marker","te\u0078t":""}`, "duplicate"},
		{`{"snapshot_id":"id","ref":{"field":"private-marker"},"text":"ok"}`, "string"},
		{`{"snapshot_id":"id","ref":"ref","text":"\ud800"}`, "Unicode"},
		{`{"snapshot_id":"id","ref":"ref","text":"\udfff"}`, "Unicode"},
		{`{"snapshot_id":"id","ref":"ref","text":"\uD800\uD800"}`, "Unicode"},
		{`{"snapshot_id":"id","ref":"ref","text":"\uDFFF\uD800"}`, "Unicode"},
		{`{"snapshot_id":"id","ref":"ref","text":"\uD834x\uDD1E"}`, "Unicode"},
		{`{"snapshot_id":"id","ref":"ref","text":"\uD800\uDC00\uDBFF\uDFFF"}`, "snapshot is not current"},
		{`{"snapshot_id":"id","ref":"ref","text":"\\ud800\ufffd"}`, "snapshot is not current"},
		{`{"snapshot_id":"id","ref":"ref","text":"value","pid":999}`, "additional properties"},
		{`{"snapshot_id":"id","ref":"ref","text":"\u0000"}`, "1024 UTF-8 bytes"},
		{`{"snapshot_id":"id","ref":"ref","text":""}`, "snapshot is not current"},
	} {
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "makc_set_text", Arguments: json.RawMessage(tt.args)})
		if err == nil {
			raw, err := json.Marshal(r)
			if err != nil || bytes.Contains(raw, []byte("private-marker")) || bytes.Contains(raw, []byte("8276304")) {
				t.Error("set_text validation echoed an argument or failed to encode the error")
			}
		}
		if err != nil || !r.IsError || len(r.Content) != 1 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, tt.want) {
			t.Fatalf("expected rejection %q before helper launch, got %+v (%v)", tt.want, r, err)
		}
		if tt.want == "Unicode" && r.Content[0].(*mcp.TextContent).Text != "set_text arguments must contain valid Unicode JSON" {
			t.Fatal("expected a sanitized Unicode error")
		}
	}
}

func TestTextOptInOnlyIssuesTextReferences(t *testing.T) {
	var o observation
	if err := json.Unmarshal([]byte(`{"focused":true,"actionFingerprint":"fixture","tree":{"nodes":[
		{"role":"AXButton","label":"A button","enabled":true,"action":"press","elementID":"fixture.button"},
		{"role":"AXTextField","label":"An editable field","enabled":true,"action":"set_text","elementID":"fixture.text"},
		{"role":"AXTextField","label":"A read-only field","enabled":false,"action":"set_text","elementID":"fixture.disabled"}
	]}}`), &o); err != nil {
		t.Fatal(err)
	}
	o.Tree.Nodes = make([]node, len(o.NativeTree.Nodes))
	state := &observations{}
	owner := new(mcp.ServerSession)
	now := time.Now()
	state.remember(owner, &o, now.Add(time.Second), actionOptions{setText: true})
	if o.ActionStatus != "ready" || o.Tree.Nodes[0].Ref != "" || o.Tree.Nodes[2].Ref != "" ||
		o.Tree.Nodes[1].Action != actionSetText || o.Tree.Nodes[1].Ref == "" {
		t.Fatalf("invalid text-only refs: %+v", o.Tree.Nodes)
	}
	binding, err := state.take(owner, actionRef{o.SnapshotID, o.Tree.Nodes[1].Ref}, actionSetText, now)
	if err != nil || binding.ElementID != "fixture.text" || o.Tree.Nodes[1].Ref == binding.ElementID {
		t.Fatalf("incorrect or non-opaque text binding: %+v (%v)", binding, err)
	}
}

func TestObservationReportsWhyActionsAreUnavailable(t *testing.T) {
	for _, tt := range []struct {
		name        string
		options     actionOptions
		focused     bool
		truncated   bool
		fingerprint string
	}{
		{"read_only", actionOptions{}, true, false, "bound"},
		{"not_focused", actionOptions{press: true}, false, false, "bound"},
		{"incomplete_tree", actionOptions{press: true}, true, true, ""},
		{"tree_changed", actionOptions{press: true}, true, false, ""},
		{"no_targets", actionOptions{press: true}, true, false, "bound"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := observation{metadata: metadata{Focused: tt.focused, Tree: tree{Truncated: tt.truncated}},
				Fingerprint: tt.fingerprint}
			state := observations{latest: &snapshot{id: "old"}}
			state.remember(new(mcp.ServerSession), &o, time.Now().Add(time.Second), tt.options)
			if o.ActionStatus != tt.name || o.SnapshotID != "" || state.latest != nil {
				t.Fatalf("unexpected action state: status=%q snapshot=%q active=%v", o.ActionStatus, o.SnapshotID, state.latest != nil)
			}
		})
	}
}

func TestActionTextLimits(t *testing.T) {
	for _, tt := range []struct {
		value string
		valid bool
	}{
		{"", true},
		{strings.Repeat("\u03bb", 512), true},
		{strings.Repeat("\u03bb", 513), false},
		{"bad\x00value", false},
		{"\xff", false},
	} {
		if got := validActionText(tt.value); got != tt.valid {
			t.Errorf("validActionText(%q) = %t, want %t", tt.value, got, tt.valid)
		}
	}
}

func TestLiveSetText(t *testing.T) {
	const input = fixtureText
	f := startLiveFixture(t, "makc Text Fixture", "makc-text-fixture", "", "--allow-set-text")
	catalog, err := f.session.ListTools(f.ctx, nil)
	if err != nil || len(catalog.Tools) != 2 || catalog.Tools[0].Name != "makc_observe" || catalog.Tools[1].Name != "makc_set_text" {
		t.Fatalf("set-text should not enable pressing: %+v (%v)", catalog, err)
	}
	first := f.ready("Plain text", actionSetText)
	current := f.readySnapshot("Plain text", actionSetText)
	second := findRef(current, "Plain text", actionSetText)
	if second.Ref == "" || second.SnapshotID == first.SnapshotID {
		t.Fatal("the latest observation did not include a new field reference")
	}
	foundPassword := false
	for _, n := range current.Tree.Nodes {
		if n.Label == "Password" && n.Role == "AXTextField" {
			foundPassword = true
			if n.Ref != "" || n.Action != "" {
				t.Fatal("the password field got a writable reference")
			}
		}
	}
	if !foundPassword {
		t.Fatal("the fixture did not expose a password field to test")
	}
	expectStale(t, f.call("makc_set_text", setTextInput{first, input}))

	// With the correct window binding and fingerprint, the native helper must
	// still refuse a direct request to write to the excluded secure control.
	raw, err := f.scope.callHelper(f.ctx, "--offer-actions", nil)
	if err != nil {
		t.Fatal(err)
	}
	var native observation
	if err := json.Unmarshal(raw, &native); err != nil || native.Fingerprint == "" {
		t.Fatalf("could not read the native fixture fingerprint: %v", err)
	}
	forbidden := "do not write"
	bad, err := json.Marshal(nativeAction{WindowID: current.WindowID, StartedAt: current.StartedAt,
		Fingerprint: native.Fingerprint, ElementID: "makc.text.secure", actionPayload: actionPayload{Text: &forbidden},
		ExpiresAtMS: time.Now().Add(10 * time.Second).UnixMilli()})
	if err != nil {
		t.Fatal(err)
	}
	// Read the fixture's native stderr directly. The MCP server deliberately
	// suppresses diagnostics from text writes because they may echo input.
	cmd := exec.CommandContext(f.ctx, f.scope.helper, "--pid", strconv.Itoa(f.scope.pid), "--title", f.scope.title, "--set-text")
	cmd.Stdin = bytes.NewReader(bad)
	var failure *exec.ExitError
	if _, err := cmd.Output(); !errors.As(err, &failure) || !bytes.Contains(failure.Stderr, []byte("window or target changed")) {
		t.Fatalf("expected the native helper to reject the secure target, got %v", err)
	}

	check := func(r *mcp.CallToolResult) {
		t.Helper()
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		raw, err := json.Marshal(r)
		if receipt.Outcome != "verified" || err != nil || strings.Contains(string(raw), input) {
			t.Fatalf("unexpected or text-bearing result: %s (%v)", receipt.Outcome, err)
		}
	}
	check(f.call("makc_set_text", setTextInput{second, input}))
	expectStale(t, f.call("makc_set_text", setTextInput{second, input}))
	after := f.waitForLabel("Exact replacement verified", "Password was modified")
	clear := findRef(after, "Plain text", actionSetText)
	if clear.Ref == "" {
		t.Fatal("no current field reference for clearing the test field")
	}
	check(f.call("makc_set_text", setTextInput{clear, ""}))
	f.waitForLabel("Plain field cleared", "Password was modified")
	t.Log("verified the exact Unicode replacement and clearing in the fixture; the secure field was unchanged")
}

func TestLiveDesktopWorkflow(t *testing.T) {
	f := startLiveFixture(t, "makc Text Fixture", "makc-text-fixture", "", "--allow-set-text", "--allow-press")
	initial := f.readySnapshot("Plain text", actionSetText)
	field := findRef(initial, "Plain text", actionSetText)
	previousButton := findRef(initial, "Confirm value", actionPress)
	if field.Ref == "" || previousButton.Ref == "" {
		t.Fatal("the initial snapshot must offer distinct text and press references")
	}
	checkOutcome := func(r *mcp.CallToolResult, want string) {
		t.Helper()
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		if receipt.Outcome != want {
			t.Fatalf("want %q, got %+v", want, receipt)
		}
	}
	checkOutcome(f.call("makc_set_text", setTextInput{field, fixtureText}), "verified")
	expectStale(t, f.call("makc_press", previousButton))
	written := f.waitForLabel("Exact replacement verified", "Confirmed exact value", "Confirmed wrong value", "Password was modified")
	button := findRef(written, "Confirm value", actionPress)
	if button.Ref == "" || button.SnapshotID == initial.SnapshotID {
		t.Fatal("the updated snapshot did not offer a fresh confirm button")
	}
	checkOutcome(f.call("makc_press", button), "accepted")
	f.waitForLabel("Confirmed exact value", "Confirmed wrong value", "Password was modified")
	t.Log("verified observe, write, re-observe, press, and confirmation in the same window and MCP session")
}

func TestLiveAttachedSheet(t *testing.T) {
	t.Setenv("MAKC_TEST_SHEET_KEYS", "1")
	f := startLiveFixture(t, "makc Text Fixture", "makc-text-fixture", "", "--allow-set-text", "--allow-press")
	hasSheetIcon := func(result *mcp.CallToolResult) bool {
		t.Helper()
		view, err := jpeg.Decode(bytes.NewReader(result.Content[1].(*mcp.ImageContent).Data))
		if err != nil {
			t.Fatal(err)
		}
		matching := 0
		bounds := view.Bounds()
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				r, g, b, _ := view.At(x, y).RGBA()
				if r > 200*257 && g < 55*257 && b > 110*257 && r > b {
					matching++
				}
			}
		}
		return matching > 40
	}
	root, initial := f.readyCapture(func(o metadata) bool {
		return findRef(o, "Open fixture sheet", actionPress).Ref != ""
	})
	if hasSheetIcon(initial) {
		t.Fatal("the test marker should not be visible before opening the sheet")
	}
	press := func(ref actionRef) {
		t.Helper()
		r := f.call("makc_press", ref)
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		if receipt.Outcome != "accepted" {
			t.Fatalf("press outcome = %+v", receipt)
		}
	}
	press(findRef(root, "Open fixture sheet", actionPress))
	active := func(o metadata) bool {
		if findRef(o, "Cancel fixture sheet", actionPress).Ref == "" {
			return false
		}
		for _, n := range o.Tree.Nodes {
			if n.Label == "Fixture sheet open after Return and Escape" {
				return true
			}
		}
		return false
	}
	sheet, capture := f.readyCapture(active)
	visible := hasSheetIcon(capture)
	for until := time.Now().Add(3 * time.Second); !visible && time.Now().Before(until); {
		sheet, capture = f.readyCapture(active)
		visible = hasSheetIcon(capture)
	}
	if !visible {
		t.Error("the attached sheet is present in Accessibility but its test icon is absent from the JPEG")
	}
	if sheet.WindowID != root.WindowID || sheet.StartedAt != root.StartedAt {
		t.Fatal("following the sheet changed the pinned window identity")
	}
	if findRef(sheet, "Confirm value", actionPress).Ref != "" || findRef(sheet, "Plain text", actionSetText).Ref != "" {
		t.Fatal("observing the modal sheet still offered actions on the blocked owner")
	}
	expectStale(t, f.call("makc_press", findRef(root, "Confirm value", actionPress)))
	other := startLiveFixture(t, "makc Native Preview", "makc-native-preview",
		`[{"kind":"move","step":1,"x":150,"y":100}]`, "--allow-press")
	other.ready("Run in test window", actionPress)
	sheet, capture = f.readyCapture(active)
	if sheet.WindowID != root.WindowID || !hasSheetIcon(capture) {
		t.Fatal("the same sheet should still be visible after returning focus")
	}
	cancel := findRef(sheet, "Cancel fixture sheet", actionPress)
	press(cancel)
	back := f.waitForLabel("Fixture sheet canceled", "Fixture sheet accepted", "Fixture sheet dismissed without a button",
		"Confirmed wrong value")
	if back.WindowID != root.WindowID || findRef(back, "Cancel fixture sheet", actionPress).Ref != "" {
		t.Fatal("canceling the sheet did not return to the original window")
	}
	expectStale(t, f.call("makc_press", cancel))
	t.Log("verified ignored Return and Escape, sheet-only actions, focus return, and stale references")
}

func TestLiveSystemSaveSheet(t *testing.T) {
	folder := t.TempDir()
	t.Setenv("MAKC_TEST_SAVE_DIR", folder)
	f := startLiveFixture(t, "makc Text Fixture", "makc-text-fixture", "", "--allow-set-text", "--allow-press")
	checkAction := func(tool string, args any, want string) {
		t.Helper()
		r := f.call(tool, args)
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		if receipt.NextTool != "makc_observe" {
			t.Fatalf("%s: expected a fresh observation, got %q", tool, receipt.NextTool)
		}
		// AppKit can present the system sheet before AXPress returns. Never
		// replay a press: both transitions must be proven by the reads below.
		if tool == "makc_press" && receipt.Outcome == "unknown" {
			t.Log("unconfirmed press; checking the resulting window without retrying")
			return
		}
		if receipt.Outcome != want {
			t.Fatalf("%s outcome = %q, want %q", tool, receipt.Outcome, want)
		}
	}

	field := f.ready("Plain text", actionSetText)
	checkAction("makc_set_text", setTextInput{field, fixtureText}, "verified")
	owner, before := f.readyCapture(func(o metadata) bool {
		return findRef(o, "Open Save dialog", actionPress).Ref != ""
	})
	open := findRef(owner, "Open Save dialog", actionPress)
	checkAction("makc_press", open, "accepted")
	sheet, image := f.readyCapture(func(o metadata) bool {
		for _, n := range o.Tree.Nodes {
			if n.Role == "AXSheet" {
				return findRef(o, "Cancel", actionPress).Ref != ""
			}
		}
		return false
	})
	if sheet.WindowID != owner.WindowID || sheet.StartedAt != owner.StartedAt {
		t.Fatal("the system Save sheet changed the selected window identity")
	}
	if bytes.Equal(before.Content[1].(*mcp.ImageContent).Data, image.Content[1].(*mcp.ImageContent).Data) {
		t.Fatal("the system Save sheet did not change the captured image")
	}
	if findRef(sheet, "Open Save dialog", actionPress).Ref != "" || findRef(sheet, "Plain text", actionSetText).Ref != "" {
		t.Fatal("the disabled owner still has action references while its Save sheet is active")
	}
	expectStale(t, f.call("makc_press", open))

	cancel := findRef(sheet, "Cancel", actionPress)
	checkAction("makc_press", cancel, "accepted")
	back := f.waitForLabel("Save canceled", "Unexpected save result")
	if back.WindowID != owner.WindowID || back.StartedAt != owner.StartedAt || findRef(back, "Cancel", actionPress).Ref != "" {
		t.Fatal("the Cancel action did not return to the selected owner window")
	}
	expectStale(t, f.call("makc_press", cancel))
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected an empty save directory after Cancel, found %d entries: %v", len(entries), err)
	}
	t.Log("verified exact text before and after a real system Save sheet, scoped Cancel, and an empty save directory")
}
