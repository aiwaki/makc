package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsOwnedModal(t *testing.T) {
	testWindowsOwnedModal(t, "")
}

func TestWindowsOwnedStockDialog(t *testing.T) {
	if os.Getenv("MAKC_WINDOWS_STOCK_DIALOG") != "1" {
		t.Skip("set MAKC_WINDOWS_STOCK_DIALOG=1 to run the owned Windows Save dialog test")
	}
	testWindowsOwnedModal(t, t.TempDir())
}

func testWindowsOwnedModal(t *testing.T, saveFolder string) {
	t.Helper()
	dir := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_WINDOWS_OBSERVER_TEST_DIR to run the Windows modal fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	title := "Makc modal fixture " + filepath.Base(t.TempDir())
	dialogTitle, closeLabel, doneLabel := title+" Dialog", "Close fixture dialog", "Dialog text exact"
	fixtureArgs := []string{"--modal-fixture", title}
	text := fixtureText
	if saveFolder != "" {
		dialogTitle, closeLabel, doneLabel = "Makc Save Test "+title, "Cancel", "Save canceled"
		fixtureArgs = []string{"--owned-stock-save-fixture", title, saveFolder}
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
		t.Cleanup(func() { _ = session.Close() })
		return session
	}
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
	observe := func(s *mcp.ClientSession) windowsSnapshot {
		t.Helper()
		r := call(s, "makc_observe", struct{}{})
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		if s == session {
			if len(r.Content) != 2 {
				t.Fatal("expected a screenshot and a text description")
			}
			if img, ok := r.Content[1].(*mcp.ImageContent); !ok || img.MIMEType != "image/jpeg" {
				t.Fatal("expected a scoped JPEG")
			}
		}
		var out windowsSnapshot
		parseResult(t, r, &out)
		return out
	}
	ref := func(o windowsSnapshot, label string, kind actionKind) actionRef {
		for _, n := range o.Tree.Nodes {
			if (label == "" || n.Label == label) && n.Action == kind && n.Ref != "" {
				return actionRef{o.SnapshotID, n.Ref}
			}
		}
		return actionRef{}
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
	wait := func(ready func(windowsSnapshot) bool) windowsSnapshot {
		t.Helper()
		var out windowsSnapshot
		for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
			out = observe(session)
			if ready(out) {
				return out
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("unexpected fixture state: title=%q modal=%t status=%q focused=%t nodes=%+v",
			out.Title, out.OwnedModal, out.ActionStatus, out.Focused, out.Tree.Nodes)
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

	root := wait(func(o windowsSnapshot) bool {
		return o.windowSelection == selected && !o.OwnedModal && ref(o, "Open fixture dialog", actionPress).Ref != ""
	})
	open := ref(root, "Open fixture dialog", actionPress)
	action("makc_press", open, "accepted")
	dialog := wait(func(o windowsSnapshot) bool {
		return o.OwnedModal && o.Title == dialogTitle && editRef(o).Ref != ""
	})
	if dialog.PID != selected.PID || dialog.StartedAt != selected.StartedAt || dialog.WindowID == selected.WindowID {
		t.Fatalf("the observed modal left the selected process: %+v", dialog.windowSelection)
	}
	if o := observe(fixed); o.OwnedModal || o.windowSelection != selected || o.SnapshotID != "" || o.Focused {
		t.Fatalf("fixed selection followed the dialog: %+v", o)
	}
	expectStale(t, call(session, "makc_press", open))
	action("makc_set_text", setTextInput{editRef(dialog), text}, "verified")
	if saveFolder != "" {
		probe := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), "--check-stock-file-name",
			strconv.Itoa(dialog.PID), strconv.FormatUint(uint64(dialog.WindowID), 10), text)
		if output, err := probe.CombinedOutput(); err != nil {
			t.Fatalf("read back the exact Windows file name: %v (%s)", err, output)
		}
	}
	dialog = wait(func(o windowsSnapshot) bool {
		return o.OwnedModal && o.Title == dialogTitle && ref(o, closeLabel, actionPress).Ref != ""
	})
	close := ref(dialog, closeLabel, actionPress)
	action("makc_press", close, "accepted")
	root = wait(func(o windowsSnapshot) bool {
		return o.windowSelection == selected && !o.OwnedModal && ref(o, "Open fixture dialog", actionPress).Ref != ""
	})
	expectStale(t, call(session, "makc_press", close))
	if saveFolder != "" {
		files, err := os.ReadDir(saveFolder)
		if err != nil || len(files) != 0 {
			t.Fatalf("the test must not save files: entries=%d error=%v", len(files), err)
		}
	}
	for _, n := range root.Tree.Nodes {
		if n.Label == doneLabel {
			return
		}
	}
	t.Fatalf("the fixture did not report %q after the dialog closed", doneLabel)
}
