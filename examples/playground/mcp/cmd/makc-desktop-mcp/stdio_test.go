package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDesktopStdioWithoutDesktop(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("this fixture speaks the macOS observer protocol")
	}
	dir := t.TempDir()
	buildCtx, stopBuild := context.WithTimeout(context.Background(), 2*time.Minute)
	defer stopBuild()
	build := func(pkg, name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		cmd := exec.CommandContext(buildCtx, "go", "build", "-buildvcs=false", "-mod=readonly", "-o", path, pkg)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, output)
		}
		return path
	}
	var clientPath string
	if dir := os.Getenv("MAKC_DESKTOP_PACKAGE_DIR"); dir != "" {
		clientPath = filepath.Join(dir, "makc-desktop-mcp")
	} else {
		clientPath = build(".", "makc-desktop-mcp")
	}
	helperPath := build("./testdata/observer", "fixture-observer")
	t.Run("session monitor failure and restart", func(t *testing.T) {
		testSessionWatchRecovery(t, helperPath)
	})
	t.Run("short caller deadline", func(t *testing.T) {
		t.Setenv("MAKC_DESKTOP_TEST_SLOW_PROBE", "1")
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := checkObserverProtocol(ctx, helperPath); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() == nil {
			t.Fatalf("expected caller deadline, got %v (context: %v)", err, ctx.Err())
		}
	})
	if runningUnderRosetta() {
		t.Run("slow Intel helper startup", func(t *testing.T) {
			t.Setenv("MAKC_DESKTOP_TEST_SLOW_PROBE", "1")
			if err := checkObserverProtocol(t.Context(), helperPath); err != nil {
				t.Fatal(err)
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	mismatch := exec.CommandContext(ctx, clientPath, "--helper", helperPath, "--pid", "123", "--title", "Protocol Fixture")
	mismatch.Env = append(os.Environ(), "MAKC_DESKTOP_TEST_PROTOCOL=3")
	if output, err := mismatch.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("incompatible makc-observe")) {
		t.Fatalf("mismatched helper was not rejected at startup: %v (%s)", err, output)
	}
	windows, err := listWindows(ctx, helperPath, "Protocol Fixture")
	if err != nil || len(windows) != 1 {
		t.Fatalf("read fixture window list: %v", err)
	}
	selection := windows[0].windowSelection
	selectionPath := filepath.Join(dir, "window.json")
	if err := saveWindowSelection(selectionPath, selection); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "require-binding"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	mixed := exec.CommandContext(ctx, clientPath, "--helper", helperPath, "--window-file", selectionPath, "--pid", "123")
	if output, err := mixed.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("cannot be combined")) {
		t.Fatalf("mixed window selection options were not rejected: %v (%s)", err, output)
	}
	cmd := exec.CommandContext(ctx, clientPath, "--helper", helperPath,
		"--window-file", selectionPath, "--allow-press", "--allow-set-text")
	cmd.Env = append(os.Environ(), "MAKC_DESKTOP_PROTOCOL_FIXTURE="+dir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-stdio-test", Version: "1"}, nil)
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
	if init := session.InitializeResult(); init.ServerInfo.Name != "makc-desktop-mcp" || init.ProtocolVersion == "" {
		t.Fatalf("unexpected initialize: %+v", init)
	}
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 3 || list.Tools[2].Name != "makc_set_text" {
		t.Fatalf("unexpected tool list: %+v (%v)", list, err)
	}
	call := func(tool string, args any) *mcp.CallToolResult {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	observe := func() metadata {
		t.Helper()
		r := call("makc_observe", struct{}{})
		if r.IsError || len(r.Content) != 2 {
			t.Fatalf("expected a complete observation: %+v", r)
		}
		var out metadata
		parseResult(t, r, &out)
		image, ok := r.Content[1].(*mcp.ImageContent)
		if !ok || image.MIMEType != "image/jpeg" || out.WindowID != 456 || !out.Focused || out.ActionStatus != "ready" {
			t.Fatal("missing or invalid scoped window image")
		}
		data, err := json.Marshal(r.StructuredContent)
		if err != nil || bytes.Contains(data, []byte("private.")) {
			t.Fatalf("observation exposes native IDs or is invalid: %v", err)
		}
		if out.Tree.Nodes[2].Ref != "" || out.NodeCount != 131 || out.NodeOffset != 0 ||
			out.NextOffset == nil || *out.NextOffset != 128 || len(out.Tree.Nodes) != 128 || out.TreeID == "" {
			t.Fatal("invalid first page or secure fixture node received a reference")
		}
		return out
	}
	reject := func(r *mcp.CallToolResult, want string) {
		t.Helper()
		if !r.IsError || len(r.Content) != 1 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, want) {
			t.Fatalf("wanted rejection %q, got %+v", want, r)
		}
	}
	set := func(ref actionRef, value string, want string) {
		t.Helper()
		r := call("makc_set_text", setTextInput{ref, value})
		data, err := json.Marshal(r)
		if err != nil || value != "" && bytes.Contains(data, []byte(value)) {
			t.Fatalf("text leaked in action response or response is invalid: %v", err)
		}
		if want == "failure" {
			reject(r, "no confirmed action result")
		} else {
			var receipt actionReceipt
			parseResult(t, r, &receipt)
			if r.IsError || receipt.Outcome != want {
				t.Fatalf("wanted %s, got %+v", want, receipt)
			}
		}
		expectStale(t, call("makc_set_text", setTextInput{ref, value}))
	}
	// No MCP requests between lock and unlock. The owner, focus and UI are unchanged.
	idle := observe()
	signalSessionChange(t, dir)
	expectStale(t, call("makc_set_text", setTextInput{findRef(idle, "Plain field", actionSetText), "must not dispatch"}))
	idle = observe()
	signalSessionChange(t, dir)
	reject(call("makc_observe", observeInput{TreeID: idle.TreeID, NodeOffset: *idle.NextOffset}), "tree_id is not current")
	expectStale(t, call("makc_press", findRef(idle, "Button", actionPress)))
	if err := os.WriteFile(filepath.Join(dir, "change-during-capture"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject(call("makc_observe", struct{}{}), "session changed during capture")
	idle = observe()
	if err := os.WriteFile(filepath.Join(dir, "session-lost"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject(call("makc_press", findRef(idle, "Button", actionPress)), "session tracking unavailable")
	expectStale(t, call("makc_press", findRef(idle, "Button", actionPress)))
	old := findRef(observe(), "Plain field", actionSetText)
	current := observe()
	expectStale(t, call("makc_set_text", setTextInput{old, "must not dispatch"}))
	reject(call("makc_set_text", setTextInput{findRef(current, "Button", actionPress), "wrong kind"}), "does not allow")
	const unicodeText = "Cafe\u0301 \u03bb \U0001f680"
	set(findRef(current, "Plain field", actionSetText), unicodeText, "verified")
	// Malformed requests must neither reach the helper nor consume a valid ref.
	safeRef := findRef(observe(), "Plain field", actionSetText)
	const marker = "stdio-private-marker"
	for _, tt := range []struct{ raw, want string }{
		{`"x\ud800y"`, "Unicode"},
		{`"x\udc00y"`, "Unicode"},
		{`["stdio-private-marker"]`, "string"},
		{`{"key":"stdio-private-marker"}`, "string"},
		{"8276304", "string"},
		{"null", "string"},
		{"", "required"},
		{`"` + strings.Repeat(marker, 60) + `"`, "1024 UTF-8 bytes"},
	} {
		args := map[string]any{"snapshot_id": safeRef.SnapshotID, "ref": safeRef.Ref}
		if tt.raw != "" {
			args["text"] = json.RawMessage(tt.raw)
		}
		r := call("makc_set_text", args)
		reject(r, tt.want)
		if tt.want == "Unicode" && r.Content[0].(*mcp.TextContent).Text != "set_text arguments must contain valid Unicode JSON" {
			t.Fatal("expected a sanitized Unicode error over stdio")
		}
		data, err := json.Marshal(r)
		if err != nil || bytes.Contains(data, []byte(marker)) || bytes.Contains(data, []byte("8276304")) {
			t.Fatal("invalid text error or reflected argument in stdio response")
		}
	}
	const preserved = "\ufffd and \\ud800"
	set(safeRef, preserved, "verified")
	set(findRef(observe(), "Plain field", actionSetText), "", "verified")
	set(findRef(observe(), "Plain field", actionSetText), "fixture-only ambiguous response", "unknown")
	set(findRef(observe(), "Plain field", actionSetText), "fixture-only sensitive diagnostic", "failure")

	first := observe()
	// A running server must not pick up a file replacement, even after a new observation.
	replacement := selection
	replacement.WindowID++
	if err := os.Remove(selectionPath); err != nil {
		t.Fatal(err)
	}
	if err := saveWindowSelection(selectionPath, replacement); err != nil {
		t.Fatal(err)
	}
	later := observeInput{TreeID: first.TreeID, NodeOffset: *first.NextOffset}
	reject(call("makc_observe", observeInput{TreeID: "forged", NodeOffset: 128}), "tree_id is not current")
	pageResult := call("makc_observe", later)
	var page metadata
	parseResult(t, pageResult, &page)
	if pageResult.IsError || page.TreeID != first.TreeID || page.NodeOffset != 128 ||
		page.NodeCount != first.NodeCount || len(page.Tree.Nodes) != 3 || page.NextOffset != nil {
		t.Fatalf("unexpected second page: %+v", page)
	}
	expectStale(t, call("makc_set_text", setTextInput{findRef(first, "Plain field", actionSetText), "must not dispatch on old page"}))
	set(findRef(page, "Late field", actionSetText), "fixture-only late page", "verified")
	reject(call("makc_observe", later), "tree_id is not current")

	first = observe()
	changed := filepath.Join(dir, "changed-tree")
	if err := os.WriteFile(changed, nil, 0600); err != nil {
		t.Fatal(err)
	}
	later = observeInput{TreeID: first.TreeID, NodeOffset: *first.NextOffset}
	reject(call("makc_observe", later), "tree changed")
	reject(call("makc_observe", later), "tree_id is not current")
	expectStale(t, call("makc_set_text", setTextInput{findRef(first, "Plain field", actionSetText), "must not dispatch on changed tree"}))
	if err := os.Remove(changed); err != nil {
		t.Fatal(err)
	}

	beforeTransient := findRef(observe(), "Plain field", actionSetText)
	transient := filepath.Join(dir, "transient-tree")
	if err := os.WriteFile(transient, nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := call("makc_observe", struct{}{})
	if r.IsError || len(r.Content) != 2 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "Take a fresh observation") {
		t.Fatalf("the unstable tree did not return an image with a recovery hint: %+v", r)
	}
	var unstable metadata
	parseResult(t, r, &unstable)
	if unstable.ActionStatus != "tree_changed" || unstable.SnapshotID != "" || unstable.ExpiresAt != nil {
		t.Fatalf("the unstable tree issued an action snapshot: %+v", unstable)
	}
	for _, n := range unstable.Tree.Nodes {
		if n.Ref != "" {
			t.Fatal("the unstable tree issued an action reference")
		}
	}
	expectStale(t, call("makc_set_text", setTextInput{beforeTransient, "must not dispatch on an unstable tree"}))
	if err := os.Remove(transient); err != nil {
		t.Fatal(err)
	}

	beforeBadImage := findRef(observe(), "Plain field", actionSetText)
	truncated := filepath.Join(dir, "truncated-image")
	if err := os.WriteFile(truncated, nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject(call("makc_observe", struct{}{}), "incomplete window image")
	expectStale(t, call("makc_set_text", setTextInput{beforeBadImage, "must not dispatch without an image"}))
	if err := os.Remove(truncated); err != nil {
		t.Fatal(err)
	}
	beforeReplacement := findRef(observe(), "Plain field", actionSetText)
	if err := os.WriteFile(filepath.Join(dir, "replacement"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject(call("makc_observe", struct{}{}), "selected window changed")
	expectStale(t, call("makc_set_text", setTextInput{beforeReplacement, "must not dispatch"}))
	ledger, err := os.Open(filepath.Join(dir, "writes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	var writes []string
	scanner := bufio.NewScanner(ledger)
	for scanner.Scan() {
		var value string
		if err := json.Unmarshal(scanner.Bytes(), &value); err != nil {
			t.Fatal(err)
		}
		writes = append(writes, value)
	}
	want := []string{unicodeText, preserved, "", "fixture-only ambiguous response", "fixture-only sensitive diagnostic", "fixture-only late page"}
	if !slices.Equal(writes, want) || scanner.Err() != nil {
		t.Fatalf("native fixture received the wrong writes: %q (%v)", writes, scanner.Err())
	}
}

func signalSessionChange(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "session-changed"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPackagedDesktopStartup(t *testing.T) {
	dir := os.Getenv("MAKC_DESKTOP_PACKAGE_DIR")
	if dir == "" {
		t.Skip("set MAKC_DESKTOP_PACKAGE_DIR to smoke-test the unpacked desktop preview")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	name := "makc-desktop-mcp"
	args := []string{"--pid", "123", "--title", "Package startup fixture"}
	if runtime.GOOS == "windows" {
		name += ".exe"
		path := filepath.Join(t.TempDir(), "selection.json")
		if err := saveWindowSelection(path, windowSelection{123, "Package startup fixture", 456, 789}); err != nil {
			t.Fatal(err)
		}
		args = []string{"--window-file", path}
	}
	binary := filepath.Join(dir, name)
	version := observerCommand(ctx, binary, "--version")
	if out, err := version.Output(); err != nil || strings.TrimSpace(string(out)) != "makc-desktop-mcp "+desktopVersion {
		t.Fatalf("packaged version: %q (%v)", out, err)
	}
	check := observerCommand(ctx, binary, "--check-install")
	check.Dir = t.TempDir()
	out, err := check.CombinedOutput()
	var got installReport
	want := installReport{Version: desktopVersion, OS: runtime.GOOS, Arch: runtime.GOARCH, Protocol: expectedProtocol()}
	if err != nil || json.Unmarshal(out, &got) != nil || got != want {
		t.Fatalf("packaged install check: %q (%v)", out, err)
	}
	mixed := observerCommand(ctx, binary, "--check-install", "--allow-press")
	if out, err := mixed.Output(); err == nil || len(out) != 0 {
		t.Fatalf("install check accepted action options: %q (%v)", out, err)
	}
	checkPackagedActionPermissions(t, binary, args)
}

func startPackagedDesktop(t *testing.T, ctx context.Context, binary string, args []string, wantVersion string) *mcp.ClientSession {
	t.Helper()
	// No --helper or actual window: startup must find and check the bundled
	// native binary without attempting an observation or requesting permission.
	cmd := observerCommand(ctx, binary, args...)
	cmd.Dir = t.TempDir()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-package-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("startup with the sibling native helper: %v", err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected package startup stderr: %s", &stderr)
		}
	})
	init := session.InitializeResult()
	if init.ServerInfo.Name != "makc-desktop-mcp" || init.ServerInfo.Version != wantVersion || init.ProtocolVersion == "" {
		t.Fatalf("unexpected packaged initialize: %+v", init)
	}
	return session
}
