package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsStockDialog(t *testing.T) {
	dir := os.Getenv("MAKC_WINDOWS_OBSERVER_TEST_DIR")
	if dir == "" || os.Getenv("MAKC_WINDOWS_STOCK_DIALOG") != "1" {
		t.Skip("set MAKC_WINDOWS_OBSERVER_TEST_DIR and MAKC_WINDOWS_STOCK_DIALOG=1 to test the system save dialog")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	folder := t.TempDir()
	title := "Makc Save Test " + filepath.Base(folder)
	helper := filepath.Join(dir, "makc-observe-windows.exe")
	probeTimes := make([]time.Duration, 0, 3)
	for range 3 {
		start := time.Now()
		if err := checkObserverProtocol(ctx, helper); err != nil {
			t.Fatal(err)
		}
		probeTimes = append(probeTimes, time.Since(start))
	}
	t.Logf("helper version probe (first/warm/warm): %v", roundTimes(probeTimes))

	app, selected := startWindowsFixture(t, ctx, dir, title, "--stock-save-dialog", title, folder)
	selectionPath := filepath.Join(t.TempDir(), "selection.json")
	if err := saveWindowSelection(selectionPath, selected); err != nil {
		t.Fatal(err)
	}
	for _, withScreenshot := range []bool{false, true} {
		testWindowsStockDialogSession(t, ctx, dir, selectionPath, selected, withScreenshot)
	}
	if err := app.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = app.Wait()
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 0 {
		t.Fatalf("the test dialog should not save anything: entries=%d error=%v", len(files), err)
	}
}

func testWindowsStockDialogSession(t *testing.T, ctx context.Context, dir, selection string, selected windowSelection, withScreenshot bool) {
	t.Helper()
	args := []string{"--window-file", selection, "--allow-set-text"}
	mode := "tree only"
	if withScreenshot {
		args = append(args, "--with-screenshot")
		mode = "tree and JPEG"
	}
	binary := filepath.Join(dir, "makc-desktop-mcp.exe")
	client := mcp.NewClient(&mcp.Implementation{Name: "makc-windows-stock-dialog", Version: "1"}, nil)
	start := time.Now()
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: observerCommand(ctx, binary, args...)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	connectTime := time.Since(start)
	call := func(tool string, input any) *mcp.CallToolResult {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: input})
		if err != nil {
			t.Fatal(err)
		}
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		return r
	}
	observe := func() windowsSnapshot {
		t.Helper()
		r := call("makc_observe", struct{}{})
		if withScreenshot {
			if len(r.Content) != 2 {
				t.Fatal("the dialog observation did not include its screenshot")
			}
			if img, ok := r.Content[1].(*mcp.ImageContent); !ok || img.MIMEType != "image/jpeg" || len(img.Data) == 0 {
				t.Fatal("the dialog image is not a JPEG")
			}
		} else if len(r.Content) != 1 {
			t.Fatal("the tree-only observation included unexpected content")
		}
		var out windowsSnapshot
		parseResult(t, r, &out)
		if out.windowSelection != selected {
			t.Fatal("the observation changed its target window")
		}
		for _, x := range out.Tree.Nodes {
			if strings.Contains(x.Label, "makc-probe-initial.txt") || strings.Contains(x.Label, "makc-probe-final") {
				t.Fatal("the editable file name leaked into the accessibility tree")
			}
		}
		return out
	}

	var out windowsSnapshot
	times := make([]time.Duration, 0, 3)
	for range 3 {
		start = time.Now()
		out = observe()
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	t.Logf("%s: initialize=%v; observe median=%v, range=%v-%v; nodes=%d",
		mode, connectTime.Round(time.Millisecond), times[1].Round(time.Millisecond),
		times[0].Round(time.Millisecond), times[len(times)-1].Round(time.Millisecond), len(out.Tree.Nodes))
	var field actionRef
	var offered int
	for _, x := range out.Tree.Nodes {
		if x.Action != actionSetText || x.Ref == "" {
			continue
		}
		offered++
		if isStockFileName(x) {
			if field.Ref != "" {
				t.Fatal("the dialog exposes more than one file name field")
			}
			field = actionRef{out.SnapshotID, x.Ref}
		}
	}
	if field.Ref == "" {
		probe := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), "--inspect-stock-edit",
			strconv.Itoa(selected.PID), strconv.FormatUint(uint64(selected.WindowID), 10))
		if output, err := probe.CombinedOutput(); err == nil {
			t.Log(strings.TrimSpace(string(output)))
		} else {
			t.Logf("could not inspect the stock dialog's provider capabilities: %v", err)
		}
		t.Fatalf("the file name field has no action reference (status=%s focused=%t truncated=%t text targets=%d)",
			out.ActionStatus, out.Focused, out.Tree.Truncated, offered)
	}
	start = time.Now()
	var receipt actionReceipt
	filename := "makc-probe-final-Cafe\u0301-\u03bb.txt"
	if !withScreenshot {
		filename = "makc-probe-final-tree-Cafe\u0301-\u03bb.txt"
	}
	parseResult(t, call("makc_set_text", setTextInput{field, filename}), &receipt)
	if receipt.Outcome != "verified" {
		t.Fatalf("changing the stock dialog's file name was not verified: %s", receipt.Outcome)
	}
	t.Logf("%s: verified file name replacement in %v; no submit", mode, time.Since(start).Round(time.Millisecond))
	probeFixture := func(mode string, args ...string) {
		t.Helper()
		base := []string{mode, strconv.Itoa(selected.PID), strconv.FormatUint(uint64(selected.WindowID), 10)}
		probe := observerCommand(ctx, filepath.Join(dir, "makc-observe-test.exe"), append(base, args...)...)
		if output, err := probe.CombinedOutput(); err != nil {
			t.Fatalf("stock dialog probe %s: %s (%v)", mode, output, err)
		}
	}
	probeFixture("--check-stock-file-name", filename)
	if !withScreenshot {
		return
	}
	fresh := observe()
	for _, x := range fresh.Tree.Nodes {
		if x.Action != actionSetText || x.Ref == "" || !x.InferredLabel || x.Label != "Focused text field" {
			continue
		}
		probeFixture("--focus-stock-search")
		params := &mcp.CallToolParams{
			Name: "makc_set_text", Arguments: setTextInput{actionRef{fresh.SnapshotID, x.Ref}, "must-not-write.txt"},
		}
		r, err := session.CallTool(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		expectTextNotSent(t, r)
		r, err = session.CallTool(ctx, params)
		if err != nil {
			t.Fatal(err)
		}
		expectStale(t, r)
		probeFixture("--check-stock-file-name", filename)
		t.Log("stock dialog: switching focus to its search box invalidated the file-name ref")
		break
	}
}

func isStockFileName(n node) bool {
	label := strings.TrimSpace(strings.TrimSuffix(strings.ReplaceAll(n.Label, "&", ""), ":"))
	return strings.EqualFold(label, "file name") || n.InferredLabel && label == "Focused text field"
}

func roundTimes(times []time.Duration) []time.Duration {
	for i := range times {
		times[i] = times[i].Round(time.Millisecond)
	}
	return times
}
