package main

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsLockedSession(t *testing.T) {
	dir := os.Getenv("MAKC_WINDOWS_LOCKED_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_WINDOWS_LOCKED_TEST_DIR in a locked session to test observer refusal")
	}
	helper := filepath.Join(dir, "makc-observe-windows.exe")
	pid := strconv.Itoa(os.Getpid())
	// No real window is needed: the session check must precede target inspection.
	for _, args := range [][]string{
		{"--list-windows", "--pid", pid},
		{"--observe", "--pid", pid, "--window-id", "1", "--process-start", "1", "--title", "Test", "--image"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), windowsObserverTimeout)
		cmd := observerCommand(ctx, helper, args...)
		var diagnostic bytes.Buffer
		cmd.Stderr = &diagnostic
		out, err := cmd.Output()
		cancel()
		if err == nil || len(out) != 0 || !strings.Contains(diagnostic.String(), "An unlocked interactive Windows desktop is required.") {
			t.Errorf("%s: expected locked-session refusal, got %v and %d output bytes", args[0], err, len(out))
		}
	}
}

func TestWindowsStdio(t *testing.T) {
	dir := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_WINDOWS_OBSERVER_TEST_DIR to the test fixture and packaged executables on an interactive desktop")
	}
	t.Run("helper has no console", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), windowsObserverTimeout)
		defer cancel()
		cmd := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), "--assert-no-console")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("helper process check failed: %s (%v)", output, err)
		}
	})
	t.Run("tree", func(t *testing.T) { testWindowsStdio(t, dir, false) })
	if os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_SCREENSHOT") == "1" {
		t.Run("screenshot", func(t *testing.T) { testWindowsStdio(t, dir, true) })
	}
}

func testWindowsStdio(t *testing.T, dir string, withScreenshot bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	title := "Makc MCP fixture \u03a9 " + filepath.Base(t.TempDir())
	app, target := startWindowsFixture(t, ctx, dir, title)
	binary := filepath.Join(dir, "makc-desktop-mcp.exe")
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := saveWindowSelection(path, target); err != nil {
		t.Fatal(err)
	}
	unpinned := observerCommand(ctx, binary, "--pid", strconv.Itoa(target.PID), "--title", target.Title)
	if output, err := unpinned.CombinedOutput(); err == nil || !strings.Contains(string(output), "requires --window-file") {
		t.Fatalf("unpinned Windows observation was not rejected: %s (%v)", output, err)
	}
	args := []string{"--window-file", path}
	if withScreenshot {
		args = append(args, "--with-screenshot")
	}
	cmd := observerCommand(ctx, binary, args...)
	client := mcp.NewClient(&mcp.Implementation{Name: "makc-windows-stdio-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	}()
	catalog, err := session.ListTools(ctx, nil)
	if err != nil || len(catalog.Tools) != 1 || catalog.Tools[0].Name != "makc_observe" ||
		catalog.Tools[0].Annotations == nil || !catalog.Tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("unexpected Windows catalog: %+v (%v)", catalog, err)
	}
	call := func(input any) *mcp.CallToolResult {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "makc_observe", Arguments: input})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := call(map[string]any{"pid": app.Process.Pid}); !r.IsError || len(r.Content) != 1 {
		t.Fatal("Windows observation accepted a caller-selected target")
	}
	result := call(struct{}{})
	wantContent := 1
	if withScreenshot {
		wantContent = 2
	}
	if result.IsError && len(result.Content) == 1 {
		if message, ok := result.Content[0].(*mcp.TextContent); ok {
			t.Fatalf("Windows observation failed: %s", message.Text)
		}
	}
	if result.IsError || len(result.Content) != wantContent {
		t.Fatalf("unexpected observation: isError=%t, content count=%d, want %d", result.IsError, len(result.Content), wantContent)
	}
	if withScreenshot {
		attached, ok := result.Content[1].(*mcp.ImageContent)
		if !ok || attached.MIMEType != "image/jpeg" {
			t.Fatal("the Windows observer did not return a JPEG")
		}
		img, err := jpeg.Decode(bytes.NewReader(attached.Data))
		if err != nil {
			t.Fatal(err)
		}
		bounds := img.Bounds()
		r, _, b, _ := img.At(bounds.Dx()*3/4, bounds.Dy()/2).RGBA()
		if r < 160*257 || b > 90*257 {
			t.Fatal("the screenshot does not show the red test window")
		}
	}
	var snapshot windowsSnapshot
	parseResult(t, result, &snapshot)
	if snapshot.windowSelection != target || snapshot.ActionStatus != "read_only" {
		t.Fatalf("unexpected window identity or state: %+v", snapshot)
	}
	var found bool
	for _, n := range snapshot.Tree.Nodes {
		found = found || n.Role == "ControlType.Button" && n.Label == "Makc fixture button"
		if strings.Contains(n.Label, "fixture-secret") || strings.Contains(n.Label, "fixture-private-edit-value") {
			t.Fatal("private control information reached the client")
		}
	}
	if !found {
		t.Fatal("the fixture button did not reach the MCP client")
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	if r := call(struct{}{}); !r.IsError || len(r.Content) != 1 ||
		!strings.Contains(r.Content[0].(*mcp.TextContent).Text, "selected process is unavailable") {
		t.Fatalf("the pinned process remained observable after exit: %+v", r)
	}
}

func startWindowsFixture(t *testing.T, ctx context.Context, dir, title string, fixtureArgs ...string) (*exec.Cmd, windowSelection) {
	t.Helper()
	if len(fixtureArgs) == 0 {
		fixtureArgs = []string{"--fixture", title}
	}
	app := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), fixtureArgs...)
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = app.Process.Kill()
		_ = app.Wait()
	})
	helper := filepath.Join(dir, "makc-observe-windows.exe")
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		options, err := listWindowsForPID(ctx, helper, app.Process.Pid)
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			// A cold guest can miss the first read-only poll during startup.
			continue
		}
		if err != nil {
			t.Fatalf("list windows for the test fixture: %v", err)
		}
		for _, option := range options {
			if option.Title == title {
				return app, option.windowSelection
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the test window did not appear")
	return nil, windowSelection{}
}

func expectTextNotSent(t *testing.T, r *mcp.CallToolResult) {
	t.Helper()
	if !r.IsError || len(r.Content) != 1 {
		t.Fatal("expected a refusal before the text write")
	}
	msg, ok := r.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(msg.Text, "text was not sent") || !strings.Contains(msg.Text, "makc_observe") ||
		strings.Contains(msg.Text, "fixture-only") || strings.Contains(msg.Text, "must-not-write") {
		t.Fatal("missing or unsafe pre-dispatch diagnostic")
	}
}

func TestWindowsStdioActions(t *testing.T) {
	dir := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_WINDOWS_OBSERVER_TEST_DIR to run the Windows action fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, selected := startWindowsFixture(t, ctx, dir, "Makc MCP action fixture "+filepath.Base(t.TempDir()))
	selectionPath := filepath.Join(t.TempDir(), "selection.json")
	if err := saveWindowSelection(selectionPath, selected); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "makc-windows-action-test", Version: "1"}, nil)
	args := []string{"--window-file", selectionPath, "--allow-press", "--allow-scroll", "--allow-set-text"}
	withScreenshot := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_SCREENSHOT") == "1"
	if withScreenshot {
		args = append(args, "--with-screenshot")
	}
	cmd := observerCommand(ctx, filepath.Join(dir, "makc-desktop-mcp.exe"), args...)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	catalog, err := session.ListTools(ctx, nil)
	if err != nil || len(catalog.Tools) != 4 || catalog.Tools[0].Name != "makc_observe" ||
		catalog.Tools[1].Name != "makc_press" || catalog.Tools[2].Name != "makc_scroll" || catalog.Tools[3].Name != "makc_set_text" {
		t.Fatalf("unexpected Windows action catalog: %+v (%v)", catalog, err)
	}
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	read := func() windowsSnapshot {
		t.Helper()
		r := call("makc_observe", struct{}{})
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		if withScreenshot {
			if len(r.Content) != 2 {
				t.Fatal("the Windows action snapshot did not include its screenshot")
			}
			if attached, ok := r.Content[1].(*mcp.ImageContent); !ok || attached.MIMEType != "image/jpeg" {
				t.Fatal("the Windows action snapshot did not include a JPEG")
			}
		}
		var out windowsSnapshot
		parseResult(t, r, &out)
		for _, n := range out.Tree.Nodes {
			if strings.Contains(n.Label, fixtureText) || strings.Contains(n.Label, "fixture-secret") ||
				strings.Contains(n.Label, "fixture-private-edit-value") || strings.Contains(n.Label, "fixture-readonly-value") ||
				strings.Contains(n.Label, "fixture-disabled-value") {
				t.Fatal("the Windows observation leaked an editable value")
			}
		}
		return out
	}
	label := func(out windowsSnapshot, want string) bool {
		for _, n := range out.Tree.Nodes {
			if n.Label == want {
				return true
			}
		}
		return false
	}
	find := func(out windowsSnapshot, kind actionKind) node {
		for _, n := range out.Tree.Nodes {
			if kind == actionPress && n.Label != "Makc fixture button" {
				continue
			}
			if n.Action == kind && n.Ref != "" {
				return n
			}
		}
		return node{}
	}
	wait := func(ready func(windowsSnapshot) bool) windowsSnapshot {
		t.Helper()
		var last windowsSnapshot
		for end := time.Now().Add(2 * helperTimeout("--observe")); time.Now().Before(end); {
			last = read()
			if ready(last) {
				return last
			}
			time.Sleep(120 * time.Millisecond)
		}
		t.Fatalf("Windows fixture did not report the expected state: action_status=%s focused=%t nodes=%d pressedOnce=%t scrollRef=%t",
			last.ActionStatus, last.Focused, len(last.Tree.Nodes), label(last, "Fixture press 1"), find(last, actionScroll).Ref != "")
		return windowsSnapshot{}
	}
	receipt := func(r *mcp.CallToolResult, want string) actionReceipt {
		t.Helper()
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var result actionReceipt
		parseResult(t, r, &result)
		if result.Outcome != want {
			t.Fatalf("action outcome = %+v, want %q", result, want)
		}
		return result
	}

	before := wait(func(o windowsSnapshot) bool { return o.ActionStatus == "ready" && find(o, actionSetText).Ref != "" })
	editCount := 0
	for _, n := range before.Tree.Nodes {
		if n.Action == actionSetText {
			editCount++
			if n.Role != "ControlType.Edit" || n.Label == "" || n.Ref == "" {
				t.Fatal("the offered Windows text target is not an identifiable edit field")
			}
		}
	}
	if editCount != 1 {
		t.Fatalf("offered %d text targets with one writable plain field in the fixture", editCount)
	}
	edit := actionRef{before.SnapshotID, find(before, actionSetText).Ref}
	invalidText := call("makc_set_text", setTextInput{edit, "two\u2028lines"})
	if !invalidText.IsError || !strings.Contains(invalidText.Content[0].(*mcp.TextContent).Text, "line breaks") {
		t.Fatal("a multiline Windows text replacement reached the native helper")
	}
	replacement := call("makc_set_text", setTextInput{edit, fixtureText})
	if !replacement.IsError {
		var details actionReceipt
		parseResult(t, replacement, &details)
		if details.Outcome != "verified" {
			observed := read()
			t.Fatalf("Windows text replacement = %q; app confirmed exact=%t and field label changed=%t",
				details.Outcome, label(observed, "Fixture text exact"),
				find(before, actionSetText).Label != find(observed, actionSetText).Label)
		}
	}
	receipt(replacement, "verified")
	expectStale(t, call("makc_set_text", setTextInput{edit, "must not dispatch"}))
	written := wait(func(o windowsSnapshot) bool {
		return label(o, "Fixture text exact") && find(o, actionSetText).Ref != ""
	})
	edit = actionRef{written.SnapshotID, find(written, actionSetText).Ref}
	receipt(call("makc_set_text", setTextInput{edit, ""}), "verified")
	before = wait(func(o windowsSnapshot) bool {
		return label(o, "Fixture text cleared") && find(o, actionPress).Ref != ""
	})

	button := actionRef{before.SnapshotID, find(before, actionPress).Ref}
	if r := call("makc_scroll", scrollInput{button, 1}); !r.IsError {
		t.Fatal("the Windows button reference was accepted for scrolling")
	}
	receipt(call("makc_press", button), "accepted")
	expectStale(t, call("makc_press", button))
	after := wait(func(o windowsSnapshot) bool {
		if label(o, "Fixture press 2") {
			t.Fatal("duplicate WinForms press")
		}
		return label(o, "Fixture press 1") && find(o, actionScroll).Ref != ""
	})
	// The WinForms provider may leave the child button in the foreground.
	// The same form must still own the next action, unlike the distractor below.
	if !after.Focused || after.windowSelection != selected || after.OwnedModal {
		t.Fatal("the WinForms press did not preserve the selected foreground window")
	}
	scroll := find(after, actionScroll)
	if scroll.ScrollPosition == nil || *scroll.ScrollPosition > 0.01 {
		t.Fatal("the Windows fixture scroll area did not start at the top")
	}
	got := receipt(call("makc_scroll", scrollInput{actionRef{after.SnapshotID, scroll.Ref}, 1}), "verified")
	if got.Position == nil || math.Abs(*got.Position-1) > 0.01 {
		t.Fatalf("the selected Windows area did not reach the bottom: %+v", got)
	}
	atEnd := wait(func(o windowsSnapshot) bool {
		position := find(o, actionScroll).ScrollPosition
		return position != nil && *position >= 0.99 && find(o, actionPress).Ref != ""
	})
	button = actionRef{atEnd.SnapshotID, find(atEnd, actionPress).Ref}

	// Each action consumes its snapshot, so keep the text probe in a
	// separate session. Both refs must be valid before focus moves.
	editClient := mcp.NewClient(&mcp.Implementation{Name: "makc-text-focus-test", Version: "1"}, nil)
	editCmd := observerCommand(ctx, filepath.Join(dir, "makc-desktop-mcp.exe"), "--window-file", selectionPath, "--allow-set-text")
	editSession, err := editClient.Connect(ctx, &mcp.CommandTransport{Command: editCmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer editSession.Close()
	field := &liveFixture{t: t, ctx: ctx, session: editSession}
	var focusedEdit windowsSnapshot
	observedEdit := field.call("makc_observe", struct{}{})
	if observedEdit.IsError {
		t.Fatal("could not observe the text field before switching focus")
	}
	parseResult(t, observedEdit, &focusedEdit)
	edit = actionRef{focusedEdit.SnapshotID, find(focusedEdit, actionSetText).Ref}
	if focusedEdit.windowSelection != selected || edit.Ref == "" || edit.SnapshotID == "" {
		t.Fatal("expected a fresh text reference before switching focus")
	}

	distractor, top := startWindowsFixture(t, ctx, dir, "Makc-Live-Distractor-"+filepath.Base(t.TempDir()))
	helper := filepath.Join(dir, "makc-observe-windows.exe")
	var focused bool
	for deadline := time.Now().Add(6 * time.Second); time.Now().Before(deadline); {
		data, err := callWindowsObserver(ctx, helper, nil, "--observe", "--pid", strconv.Itoa(top.PID),
			"--window-id", strconv.FormatUint(uint64(top.WindowID), 10),
			"--process-start", strconv.FormatUint(top.StartedAt, 10), "--title", top.Title)
		if err != nil {
			t.Fatal(err)
		}
		out, err := decodeWindowsObservation(data, top, windowsOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Focused {
			focused = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !focused {
		t.Fatal("the second fixture did not receive focus")
	}
	rejected := call("makc_press", button)
	if !rejected.IsError || !strings.Contains(rejected.Content[0].(*mcp.TextContent).Text, "foreground window") {
		t.Fatalf("action was not rejected when the selected fixture lost focus: %+v", rejected)
	}
	expectStale(t, call("makc_press", button))
	write := setTextInput{edit, "must-not-write"}
	expectTextNotSent(t, field.call("makc_set_text", write))
	expectStale(t, field.call("makc_set_text", write))
	if err := distractor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = distractor.Wait()
	if o := read(); !label(o, "Fixture press 1") {
		t.Fatal("focus-loss rejection did not leave the selected test window unchanged")
	}
}
