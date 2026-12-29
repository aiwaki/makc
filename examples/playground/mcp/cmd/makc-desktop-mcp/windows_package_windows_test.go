package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsStdioWithoutDesktop(t *testing.T) {
	t.Run("selected window", func(t *testing.T) { testWindowsStdioWithoutDesktop(t, false) })
	t.Run("owned modal", func(t *testing.T) { testWindowsStdioWithoutDesktop(t, true) })
}

func testWindowsStdioWithoutDesktop(t *testing.T, followOwnedModal bool) {
	dir := t.TempDir()
	buildCtx, stopBuild := context.WithTimeout(context.Background(), 2*time.Minute)
	defer stopBuild()
	build := func(pkg, name string) string {
		t.Helper()
		out := filepath.Join(dir, name)
		cmd := exec.CommandContext(buildCtx, "go", "build", "-buildvcs=false", "-mod=readonly", "-o", out, pkg)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, output)
		}
		return out
	}
	var binary string
	if packaged := os.Getenv("MAKC_DESKTOP_PACKAGE_DIR"); packaged != "" {
		binary = filepath.Join(packaged, "makc-desktop-mcp.exe")
	} else {
		binary = build(".", "makc-desktop-mcp.exe")
	}
	helper := os.Getenv("MAKC_DESKTOP_FIXTURE_BINARY")
	if helper == "" {
		helper = build("./testdata/observer", "fixture-observer.exe")
	}
	path := filepath.Join(dir, "selection.json")
	if err := saveWindowSelection(path, windowSelection{123, "Protocol Fixture", 456, 789}); err != nil {
		t.Fatal(err)
	}
	args := []string{"--helper", helper, "--window-file", path, "--with-screenshot", "--allow-set-text"}
	if followOwnedModal {
		args = append(args, "--follow-owned-modal")
	}
	env := append(os.Environ(), "MAKC_DESKTOP_TEST_OS=windows", "MAKC_DESKTOP_PROTOCOL_FIXTURE="+dir)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	// Older observers cannot report session transitions between requests.
	for _, version := range []string{"5", "6", "7", "8"} {
		mismatch := observerCommand(ctx, binary, args...)
		mismatch.Env = append(append([]string(nil), env...), "MAKC_DESKTOP_TEST_PROTOCOL="+version)
		if output, err := mismatch.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("incompatible makc-observe")) {
			t.Fatalf("incompatible helper %s was not rejected: %v (%s)", version, err, output)
		}
	}
	cmd := observerCommand(ctx, binary, args...)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "windows-stdio-fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected server stderr: %s", &stderr)
		}
	}()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 2 || list.Tools[0].Name != "makc_observe" || list.Tools[1].Name != "makc_set_text" {
		t.Fatalf("unexpected fake Windows catalog: %+v (%v)", list, err)
	}
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	observe := func() actionRef {
		t.Helper()
		r := call("makc_observe", struct{}{})
		if r.IsError || len(r.Content) != 2 {
			t.Fatalf("no scoped Windows JPEG: %+v", r)
		}
		image, ok := r.Content[1].(*mcp.ImageContent)
		if !ok || image.MIMEType != "image/jpeg" {
			t.Fatal("Windows observation did not include a JPEG")
		}
		var out windowsSnapshot
		parseResult(t, r, &out)
		raw, err := json.Marshal(r.StructuredContent)
		if err != nil || bytes.Contains(raw, []byte("private.fixture-edit")) ||
			out.ActionStatus != "ready" || len(out.Tree.Nodes) != 2 || out.Tree.Nodes[1].Ref == "" {
			t.Fatalf("invalid or unredacted Windows snapshot: %s (%v)", raw, err)
		}
		wantWindowID := uint32(456)
		if followOwnedModal {
			wantWindowID = 457
		}
		if out.OwnedModal != followOwnedModal || out.WindowID != wantWindowID {
			t.Fatalf("Windows observation does not match the selected scope: %+v", out.windowSelection)
		}
		return actionRef{out.SnapshotID, out.Tree.Nodes[1].Ref}
	}
	idle := observe()
	signalSessionChange(t, dir)
	expectStale(t, call("makc_set_text", setTextInput{idle, "must not dispatch"}))
	old := observe()
	background := filepath.Join(dir, "background")
	if err := os.WriteFile(background, nil, 0600); err != nil {
		t.Fatal(err)
	}
	inactive := call("makc_observe", struct{}{})
	if inactive.IsError {
		t.Fatalf("background observation failed: %+v", inactive)
	}
	var out windowsSnapshot
	parseResult(t, inactive, &out)
	if out.ActionStatus != "not_focused" || out.Focused || out.OwnedModal || out.WindowID != 456 ||
		out.SnapshotID != "" || out.ExpiresAt != nil || len(out.Tree.Nodes) != 2 {
		t.Fatalf("unexpected background snapshot: %+v", out)
	}
	for _, n := range out.Tree.Nodes {
		if n.Action != "" || n.Ref != "" {
			t.Fatal("background observation offered an action")
		}
	}
	if err := os.Remove(background); err != nil {
		t.Fatal(err)
	}
	// Regaining focus must not revive the reference from before focus loss.
	expectStale(t, call("makc_set_text", setTextInput{old, "must not dispatch"}))
	ref := observe()
	if ref == old {
		t.Fatal("reused the previous action reference")
	}
	r := call("makc_set_text", setTextInput{ref, fixtureText})
	var receipt actionReceipt
	parseResult(t, r, &receipt)
	if r.IsError || receipt.Outcome != "verified" {
		t.Fatalf("unexpected Windows write receipt: %+v", r)
	}
	expectStale(t, call("makc_set_text", setTextInput{ref, "must not dispatch"}))
	ref = observe()
	rejected := call("makc_set_text", setTextInput{ref, "fixture-only rejected"})
	expectTextNotSent(t, rejected)
	expectStale(t, call("makc_set_text", setTextInput{ref, "must not dispatch"}))
	ref = observe()
	failure := call("makc_set_text", setTextInput{ref, "fixture-only secret"})
	if !failure.IsError || len(failure.Content) != 1 {
		t.Fatal("expected a redacted Windows action error")
	}
	if diagnostic := failure.Content[0].(*mcp.TextContent).Text; strings.Contains(diagnostic, "fixture-only secret") ||
		!strings.Contains(diagnostic, "no confirmed action result") || !strings.Contains(diagnostic, "observe again") {
		t.Fatalf("unexpected Windows action diagnostic: %s", diagnostic)
	}
	ref = observe()
	if err := os.WriteFile(filepath.Join(dir, "replacement"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	r = call("makc_observe", struct{}{})
	if !r.IsError || len(r.Content) != 1 {
		t.Fatal("a replacement Windows window was returned")
	}
	expectStale(t, call("makc_set_text", setTextInput{ref, "must not dispatch"}))
	raw, err := os.ReadFile(filepath.Join(dir, "windows-writes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var recorded string
	if err := json.Unmarshal(raw, &recorded); err != nil || recorded != fixtureText {
		t.Fatalf("expected exactly one exact Unicode write: %q (%v)", raw, err)
	}
}
