package main

import (
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPageTokenPinsOwnerAndTree(t *testing.T) {
	now := time.Now()
	owner, other := new(mcp.ServerSession), new(mcp.ServerSession)
	var state observations
	first := observation{TreeFingerprint: "first"}
	if err := state.beginPage(owner, observeInput{}, now); err != nil {
		t.Fatal(err)
	}
	if err := state.endPage(owner, observeInput{}, &first, now); err != nil || first.TreeID == "" {
		t.Fatalf("new page binding: %+v, %v", first, err)
	}
	later := observeInput{TreeID: first.TreeID, NodeOffset: nodePageSize}
	if err := state.beginPage(owner, later, now); err != nil {
		t.Fatal(err)
	}
	if err := state.beginPage(other, later, now); err == nil {
		t.Fatal("a second session used the first session's tree ID")
	}
	if err := state.beginPage(owner, later, now.Add(pageTTL)); err == nil {
		t.Fatal("accepted an expired tree ID")
	}
	same := observation{TreeFingerprint: "first"}
	if err := state.endPage(owner, later, &same, now); err != nil || same.TreeID != first.TreeID {
		t.Fatalf("page lost its tree binding: %+v, %v", same, err)
	}
	if err := state.endPage(owner, later, &observation{TreeFingerprint: "changed"}, now); err == nil || state.page != nil {
		t.Fatal("changed tree did not invalidate later pages")
	}
}

func TestLiveLargeTreeSecondPagePress(t *testing.T) {
	f := startLiveFixture(t, "makc Large Tree Fixture", "makc-large-fixture", "", "--allow-press")
	firstPage := func() metadata {
		return f.readyObservation(func(out metadata) bool {
			return out.Focused && !out.Tree.Truncated && out.NodeCount > nodePageSize &&
				out.NextOffset != nil && out.ActionStatus != "tree_changed"
		})
	}
	nextPage := func(out metadata) metadata {
		r := f.call("makc_observe", observeInput{TreeID: out.TreeID, NodeOffset: *out.NextOffset})
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var page metadata
		parseResult(t, r, &page)
		if page.TreeID != out.TreeID || page.NodeCount != out.NodeCount || page.NodeOffset != *out.NextOffset {
			t.Fatalf("unexpected page: %+v", page)
		}
		return page
	}
	first := firstPage()
	if findRef(first, "Confirm page two", actionPress).Ref != "" || len(first.Tree.Nodes) != nodePageSize {
		t.Fatal("the target must not be on the first page")
	}
	second := nextPage(first)
	ref := findRef(second, "Confirm page two", actionPress)
	if ref.Ref == "" {
		t.Fatal("the second page did not offer the target's action reference")
	}
	r := f.call("makc_press", ref)
	if r.IsError {
		t.Fatal(r.Content[0].(*mcp.TextContent).Text)
	}
	var receipt actionReceipt
	parseResult(t, r, &receipt)
	if receipt.Outcome != "accepted" {
		t.Fatalf("press outcome: %s", receipt.Outcome)
	}
	expectStale(t, f.call("makc_press", ref))
	old := f.call("makc_observe", observeInput{TreeID: first.TreeID, NodeOffset: *first.NextOffset})
	if !old.IsError || !strings.Contains(old.Content[0].(*mcp.TextContent).Text, "tree_id is not current") {
		t.Fatalf("old tree could be paged after an action: %+v", old)
	}
	after := nextPage(firstPage())
	for _, n := range after.Tree.Nodes {
		if n.Label == "Page two button confirmed" {
			t.Logf("verified a press on page two of a %d-node native accessibility tree", after.NodeCount)
			return
		}
	}
	t.Fatal("the target app did not confirm the action on page two")
}
