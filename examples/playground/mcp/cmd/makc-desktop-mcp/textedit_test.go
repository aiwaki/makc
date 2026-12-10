package main

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestLiveTextEditDocument(t *testing.T) {
	dir := os.Getenv("MAKC_TEXTEDIT_TEST_DIR")
	if dir == "" {
		t.Skip("set MAKC_TEXTEDIT_TEST_DIR for the temporary TextEdit document smoke test")
	}
	selectionPath := filepath.Join(dir, "textedit-window.json")
	selected, err := loadWindowSelection(selectionPath)
	if err != nil {
		t.Fatal(err)
	}
	title := selected.Title
	if !filepath.IsAbs(dir) || filepath.Base(title) != title ||
		!strings.HasPrefix(title, "makc-probe-") || !strings.HasSuffix(title, ".txt") {
		t.Fatal("expected an absolute fixture directory and a selection for its synthetic document")
	}
	doc, err := os.ReadFile(filepath.Join(dir, title))
	var fixture strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&fixture, "Makc test line %03d\n", i)
	}
	if err != nil || string(doc) != fixture.String() {
		t.Fatal("the target is not the expected synthetic TextEdit document")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	windows, err := listWindows(ctx, filepath.Join(dir, "makc-observe"), "com.apple.TextEdit")
	if err != nil {
		t.Fatal(err)
	}
	match := false
	for _, w := range windows {
		match = match || w.windowSelection == selected
	}
	if !match {
		t.Fatal("the selected window is not the visible TextEdit fixture")
	}
	session := connectLive(t, ctx, filepath.Join(dir, "makc-desktop-mcp"),
		"--window-file", selectionPath, "--allow-scroll", "--allow-set-text")
	f := &liveFixture{t: t, ctx: ctx, session: session}
	first := f.readySnapshot("Scrollable area", actionScroll)
	assertInferred := func(out metadata, label string, kind actionKind) node {
		t.Helper()
		for _, n := range out.Tree.Nodes {
			if n.Label == label && n.InferredLabel && n.Action == kind && n.Ref != "" {
				return n
			}
		}
		t.Fatalf("no inferred %s reference for %q", kind, label)
		return node{}
	}
	area := assertInferred(first, "Scrollable area", actionScroll)
	field := assertInferred(first, "Document text", actionSetText)
	if area.ScrollPosition == nil || *area.ScrollPosition > 0.01 {
		t.Fatal("the new TextEdit document is not at the top")
	}
	requireVerified := func(r *mcp.CallToolResult) actionReceipt {
		t.Helper()
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var receipt actionReceipt
		parseResult(t, r, &receipt)
		if receipt.Outcome != "verified" {
			t.Fatalf("unexpected action outcome: %+v", receipt)
		}
		return receipt
	}
	move := requireVerified(f.call("makc_scroll", scrollInput{actionRef{first.SnapshotID, area.Ref}, 1}))
	if move.Position == nil || math.Abs(*move.Position-1) > 0.01 {
		t.Fatal("the TextEdit scrollbar did not reach the bottom")
	}
	expectStale(t, f.call("makc_set_text", setTextInput{actionRef{first.SnapshotID, field.Ref}, fixtureText}))
	hasTextRef := func(out metadata) bool { return findRef(out, "Document text", actionSetText).Ref != "" }
	next, before := f.readyCapture(hasTextRef)
	moved := assertInferred(next, "Scrollable area", actionScroll)
	if moved.ScrollPosition == nil || math.Abs(*moved.ScrollPosition-1) > 0.01 {
		t.Fatal("the fresh observation did not confirm the TextEdit scroll position")
	}
	field = assertInferred(next, "Document text", actionSetText)
	requireVerified(f.call("makc_set_text", setTextInput{actionRef{next.SnapshotID, field.Ref}, fixtureText}))
	expectStale(t, f.call("makc_set_text", setTextInput{actionRef{next.SnapshotID, field.Ref}, "stale fixture write"}))
	after, result := f.readyCapture(hasTextRef)
	if result.IsError || after.WindowID != selected.WindowID || after.StartedAt != selected.StartedAt {
		t.Fatal("could not re-observe the same TextEdit document after the write")
	}
	if bytes.Equal(before.Content[1].(*mcp.ImageContent).Data, result.Content[1].(*mcp.ImageContent).Data) {
		t.Fatal("the TextEdit screenshot did not change after replacing the document")
	}
	for _, n := range after.Tree.Nodes {
		if strings.Contains(n.Label, fixtureText) {
			t.Fatal("the replacement text unexpectedly appeared in an accessibility label")
		}
	}
	t.Log("verified scroll, exact Unicode replacement and a fresh screenshot of the selected stock TextEdit document")
}
