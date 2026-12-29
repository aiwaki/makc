package main

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestScrollToolAndPositionRange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	server := newServer(&windowScope{pid: 123, title: "Test", helper: "must-not-run"}, actionOptions{scroll: true}, nil)
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "scroll-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 2 || list.Tools[0].Name != "makc_observe" || list.Tools[1].Name != "makc_scroll" {
		t.Fatalf("unexpected tool catalog: %v (%v)", list, err)
	}
	for _, tt := range []struct {
		args string
		want string
	}{
		{`{"snapshot_id":"id","ref":"ref"}`, "required"},
		{`{"snapshot_id":"id","ref":"ref","position":null}`, "number"},
		{`{"snapshot_id":"id","ref":"ref","position":1.1}`, "from 0 to 1"},
		{`{"snapshot_id":"id","ref":"ref","position":-0.1}`, "from 0 to 1"},
		{`{"snapshot_id":"id","ref":"ref","position":0}`, "snapshot is not current"},
		{`{"snapshot_id":"id","ref":"ref","position":1}`, "snapshot is not current"},
	} {
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "makc_scroll", Arguments: json.RawMessage(tt.args)})
		if err != nil || !r.IsError || len(r.Content) != 1 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, tt.want) {
			t.Fatalf("expected rejection %q before helper launch, got %+v (%v)", tt.want, r, err)
		}
	}
	if validScrollPosition(math.NaN()) || validScrollPosition(math.Inf(1)) {
		t.Fatal("nonfinite positions were allowed")
	}
}

func TestScrollReceiptMatchesRequest(t *testing.T) {
	for _, tt := range []struct {
		name     string
		position float64
		response string
		valid    bool
	}{
		{"wrong position", 0.8, `{"outcome":"verified","position":0.2}`, false},
		{"no measurement", 0.8, `{"outcome":"verified"}`, false},
		{"out of range", 1, `{"outcome":"verified","position":1.001}`, false},
		{"too far", 0.7, `{"outcome":"verified","position":0.7101}`, false},
		{"within tolerance", 0.8, `{"outcome":"verified","position":0.795}`, true},
		{"boundary", 0, `{"outcome":"verified","position":0.01}`, true},
		{"rounded upper boundary", 0.7, `{"outcome":"verified","position":0.71}`, true},
		{"rounded lower boundary", 1, `{"outcome":"verified","position":0.99}`, true},
		{"above rounding margin", 0.7, `{"outcome":"verified","position":0.71000000000001}`, false},
		{"unverified", 0.8, `{"outcome":"unverified","position":0.2}`, true},
		{"unknown", 0.8, `{"outcome":"unknown"}`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			owner := new(mcp.ServerSession)
			state := observations{gate: make(chan struct{}, 1), check: stableSession, latest: &snapshot{
				owner: owner, id: "snapshot", expires: time.Now().Add(time.Minute),
				elements: map[string]elementAction{"area": {id: "pane", kind: actionScroll}},
			}}
			count := 0
			call := func() error {
				_, _, err := state.runAction(t.Context(), func(context.Context, string, []byte) ([]byte, error) {
					count++
					return []byte(tt.response), nil
				}, owner, actionRef{"snapshot", "area"}, actionScroll, actionPayload{Position: &tt.position})
				return err
			}
			if err := call(); tt.valid != (err == nil) || err != nil && !strings.Contains(err.Error(), "observe again") {
				t.Fatalf("unexpected receipt handling: %v", err)
			}
			if err := call(); err == nil || !strings.Contains(err.Error(), "snapshot is not current") || count != 1 {
				t.Fatalf("scroll ref was not consumed: %v (dispatched %d times)", err, count)
			}
		})
	}
}

func TestLiveScrollMovesOnlySelectedViewport(t *testing.T) {
	f := startLiveFixture(t, "makc Scroll Fixture", "makc-scroll-fixture", "", "--allow-scroll")
	f.ready("Main pane", actionScroll)
	atTop := f.waitForLabel("Both panes at top", "Second pane moved")
	assertPosition := func(out metadata, label string, want float64) {
		t.Helper()
		for _, node := range out.Tree.Nodes {
			if node.Label == label && node.Action == actionScroll && node.ScrollPosition != nil &&
				math.Abs(*node.ScrollPosition-want) <= 0.01 {
				return
			}
		}
		t.Fatalf("no matching observation for %q at %v: %+v", label, want, out.Tree.Nodes)
	}
	assertPosition(atTop, "Main pane", 0)
	assertPosition(atTop, "Second pane", 0)
	scroll := func(out metadata, position float64) {
		t.Helper()
		ref := findRef(out, "Main pane", actionScroll)
		if ref.Ref == "" {
			t.Fatal("no current scroll reference")
		}
		r := f.call("makc_scroll", scrollInput{ref, position})
		if r.IsError {
			t.Fatal(r.Content[0].(*mcp.TextContent).Text)
		}
		var got actionReceipt
		parseResult(t, r, &got)
		if got.Outcome != "verified" || got.Position == nil || math.Abs(*got.Position-position) > 0.01 {
			t.Fatalf("scroll position not verified: %+v", got)
		}
		expectStale(t, f.call("makc_scroll", scrollInput{ref, 0}))
	}
	scroll(atTop, 0.65)
	scrolled := f.waitForLabel("Main pane scrolled", "Second pane moved")
	assertPosition(scrolled, "Main pane", 0.65)
	assertPosition(scrolled, "Second pane", 0)
	scroll(scrolled, 1)
	atBottom := f.waitForLabel("Main pane at bottom", "Second pane moved")
	assertPosition(atBottom, "Main pane", 1)
	scroll(atBottom, 0)
	atTop = f.waitForLabel("Both panes at top", "Second pane moved")
	assertPosition(atTop, "Main pane", 0)
	assertPosition(atTop, "Second pane", 0)
	t.Log("verified that the selected document viewport moved down and back to the top without moving the second pane")
}
