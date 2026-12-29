package main

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsOwnedModal(t *testing.T) {
	testWindowsOwnedModal(t, windowsModalDir(t), "--modal-fixture", "", nil)
}

func TestWindowsClassicModalSinglePress(t *testing.T) {
	testWindowsOwnedModal(t, windowsModalDir(t), "--classic-modal-fixture", "", nil)
}

func TestWindowsOwnedStockDialog(t *testing.T) {
	if os.Getenv("MAKC_WINDOWS_STOCK_DIALOG") != "1" {
		t.Skip("set MAKC_WINDOWS_STOCK_DIALOG=1 to run the owned Windows Save dialog test")
	}
	testWindowsOwnedModal(t, windowsModalDir(t), "--owned-stock-save-fixture", t.TempDir(), nil)
}

func windowsModalDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_WINDOWS_OBSERVER_TEST_DIR to run the Windows modal fixture")
	}
	return dir
}

func observeFixture(t *testing.T, ctx context.Context, s *mcp.ClientSession, image bool) (windowsSnapshot, error) {
	t.Helper()
	r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "makc_observe", Arguments: struct{}{}})
	if err != nil {
		return windowsSnapshot{}, err
	}
	if r.IsError {
		return windowsSnapshot{}, errors.New(r.Content[0].(*mcp.TextContent).Text)
	}
	if image {
		if len(r.Content) != 2 {
			return windowsSnapshot{}, errors.New("expected a screenshot and a text description")
		}
		img, ok := r.Content[1].(*mcp.ImageContent)
		if !ok || img.MIMEType != "image/jpeg" {
			return windowsSnapshot{}, errors.New("expected a scoped JPEG")
		}
		if _, err := jpeg.Decode(bytes.NewReader(img.Data)); err != nil {
			return windowsSnapshot{}, err
		}
	} else if len(r.Content) != 1 {
		return windowsSnapshot{}, errors.New("unexpected content in tree-only observation")
	}
	var out windowsSnapshot
	parseResult(t, r, &out)
	return out, nil
}

func testWindowsOwnedModal(t *testing.T, dir, mode, saveFolder string, progress func(string)) {
	t.Helper()
	var phase string
	stage := func(name string) {
		phase = name
		t.Log(name)
		if progress != nil {
			progress(name)
		}
	}
	stage("select fixture")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	title := "Makc modal fixture " + filepath.Base(t.TempDir())
	dialogTitle, closeLabel, doneLabel := title+" Dialog", "Close fixture dialog", "Dialog text exact"
	fixtureArgs := []string{mode, title}
	text := fixtureText
	if saveFolder != "" {
		dialogTitle, closeLabel, doneLabel = "Makc Save Test "+title, "Cancel", "Draft intact; save canceled"
		fixtureArgs = append(fixtureArgs, saveFolder)
		text = "makc-owned-save-Cafe\u0301-\u03bb.txt"
	}
	_, selected := startWindowsFixture(t, ctx, dir, title, fixtureArgs...)
	selectionPath := filepath.Join(t.TempDir(), "selection.json")
	if err := saveWindowSelection(selectionPath, selected); err != nil {
		t.Fatal(err)
	}
	connect := func(options ...string) *mcp.ClientSession {
		t.Helper()
		executable := filepath.Join(dir, "makc-desktop-mcp.exe")
		args := append([]string{"--window-file", selectionPath, "--allow-press", "--allow-set-text"}, options...)
		client := mcp.NewClient(&mcp.Implementation{Name: "makc-owned-modal-test", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.CommandTransport{Command: observerCommand(ctx, executable, args...)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := session.Close(); err != nil {
				t.Errorf("close MCP session: %v", err)
			}
		})
		return session
	}
	stage("connect MCP")
	session := connect("--follow-owned-modal", "--with-screenshot")
	fixed := connect()
	call := func(s *mcp.ClientSession, tool string, input any) *mcp.CallToolResult {
		t.Helper()
		r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	read := func(ctx context.Context) (windowsSnapshot, error) {
		return observeFixture(t, ctx, session, true)
	}
	ref := func(o windowsSnapshot, label string, kind actionKind) actionRef {
		var found actionRef
		for _, n := range o.Tree.Nodes {
			if (label == "" || n.Label == label) && n.Action == kind && n.Ref != "" {
				if found.Ref != "" {
					t.Fatalf("ambiguous %s target in the fixture", kind)
				}
				found = actionRef{o.SnapshotID, n.Ref}
			}
		}
		return found
	}
	editRef := func(o windowsSnapshot) actionRef {
		if saveFolder == "" {
			return ref(o, "", actionSetText)
		}
		var edit actionRef
		for _, n := range o.Tree.Nodes {
			if n.Action == actionSetText && n.Ref != "" && isStockFileName(n) {
				if edit.Ref != "" {
					t.Fatal("more than one edit could be the file-name field")
				}
				edit = actionRef{o.SnapshotID, n.Ref}
			}
		}
		return edit
	}
	wait := func(transitioning bool, ready func(windowsSnapshot) bool) windowsSnapshot {
		t.Helper()
		var out windowsSnapshot
		for until := time.Now().Add(2 * helperTimeout("--observe")); time.Now().Before(until); {
			var err error
			out, err = readFocusedFixture(ctx, read)
			if err != nil {
				if errors.Is(err, errFixtureFocus) {
					stage(phase + ": not_focused")
				}
				if !transitioning || err.Error() != "The owned modal dialog changed or is no longer active. Observe the window again." {
					t.Fatal(err)
				}
				t.Log("modal changed during capture; waiting for a fresh observation")
			} else if ready(out) {
				return out
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("unexpected fixture state: modal=%t status=%q focused=%t nodes=%d",
			out.OwnedModal, out.ActionStatus, out.Focused, len(out.Tree.Nodes))
		return windowsSnapshot{}
	}
	action := func(tool string, input any, want string) {
		t.Helper()
		r := call(session, tool, input)
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		if receipt.Outcome != want {
			t.Fatalf("%s = %+v, want %q", tool, receipt, want)
		}
	}

	if saveFolder != "" {
		stage("fill draft")
		draft := wait(false, func(o windowsSnapshot) bool {
			return o.windowSelection == selected && !o.OwnedModal && ref(o, "", actionSetText).Ref != ""
		})
		action("makc_set_text", setTextInput{ref(draft, "", actionSetText), "makc unsaved draft"}, "verified")
		t.Log("verified the draft in the selected window")
	}
	stage("open dialog")
	root := wait(false, func(o windowsSnapshot) bool {
		return o.windowSelection == selected && !o.OwnedModal && ref(o, "Open fixture dialog", actionPress).Ref != ""
	})
	open := ref(root, "Open fixture dialog", actionPress)
	// The dialog stays open until the client receives this response and
	// explicitly closes it. A synchronous modal press cannot pass this test.
	action("makc_press", open, "accepted")
	dialog := wait(true, func(o windowsSnapshot) bool {
		return o.OwnedModal && o.Title == dialogTitle && editRef(o).Ref != ""
	})
	if dialog.PID != selected.PID || dialog.StartedAt != selected.StartedAt || dialog.WindowID == selected.WindowID {
		t.Fatalf("the observed modal left the selected process: %+v", dialog.windowSelection)
	}
	// Use the original field ref immediately. A separate owner scan here
	// can leave the ref out of date by the time the write starts.
	stage("edit dialog field")
	action("makc_set_text", setTextInput{editRef(dialog), text}, "verified")
	if saveFolder != "" {
		probe := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), "--check-stock-file-name",
			strconv.Itoa(dialog.PID), strconv.FormatUint(uint64(dialog.WindowID), 10), text)
		if output, err := probe.CombinedOutput(); err != nil {
			t.Fatalf("read back the exact Windows file name: %v (%s)", err, output)
		}
		t.Log("verified the system Save dialog and exact Unicode file name")
	}
	// This deliberately observes the inactive owner. Never wait for its focus.
	if o, err := observeFixture(t, ctx, fixed, false); err != nil {
		t.Fatal(err)
	} else if o.OwnedModal || o.windowSelection != selected || o.SnapshotID != "" || o.Focused {
		t.Fatalf("fixed selection followed the dialog: %+v", o)
	}
	expectStale(t, call(session, "makc_press", open))
	stage("close dialog")
	dialogID := dialog.windowSelection
	dialog = wait(false, func(o windowsSnapshot) bool {
		return o.OwnedModal && o.windowSelection == dialogID && ref(o, closeLabel, actionPress).Ref != ""
	})
	close := ref(dialog, closeLabel, actionPress)
	action("makc_press", close, "accepted")
	stage("verify owner and cleanup")
	wait(true, func(o windowsSnapshot) bool {
		if o.windowSelection != selected || o.OwnedModal || ref(o, "Open fixture dialog", actionPress).Ref == "" {
			return false
		}
		for _, n := range o.Tree.Nodes {
			if n.Label == "Repeated open press" {
				t.Fatal("one makc_press produced multiple BN_CLICKED notifications")
			}
			if n.Label == doneLabel {
				return true
			}
		}
		return false
	})
	expectStale(t, call(session, "makc_press", close))
	if mode == "--classic-modal-fixture" {
		t.Log("verified one Win32 button notification and one owned dialog")
	}
	if saveFolder != "" {
		files, err := os.ReadDir(saveFolder)
		if err != nil || len(files) != 0 {
			t.Fatalf("the test must not save files: entries=%d error=%v", len(files), err)
		}
		t.Log("Cancel confirmed; original draft intact; stale ref rejected; saved_files=0")
	}
}
