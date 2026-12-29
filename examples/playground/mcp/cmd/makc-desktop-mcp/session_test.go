package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func stableSession(context.Context) (bool, error) { return false, nil }

func TestSessionBoundaryRevokesIdleActions(t *testing.T) {
	for _, kind := range []actionKind{actionPress, actionSetText, actionScroll} {
		t.Run(string(kind), func(t *testing.T) {
			owner := new(mcp.ServerSession)
			before := &snapshot{owner: owner, id: "before", expires: time.Now().Add(snapshotTTL),
				elements: map[string]elementAction{"target": {kind: kind, id: "id"}}}
			state := &observations{
				gate: make(chan struct{}, 1), latest: before, page: &pageBinding{id: "old-page"},
				check: func(context.Context) (bool, error) { return true, nil },
			}
			dispatch := func(context.Context, string, []byte) ([]byte, error) {
				t.Fatal("pre-lock action reached dispatcher")
				return nil, nil
			}
			_, _, err := state.runAction(t.Context(), dispatch, owner, actionRef{"before", "target"}, kind, actionPayload{})
			if !errors.Is(err, errStaleSnapshot) || state.latest != nil || state.page != nil {
				t.Fatalf("did not revoke both bindings: %v", err)
			}
		})
	}
}

func TestQueuedPressAfterSessionChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		state, server, client := connectActionLifecycle(t, func(context.Context, string, []byte) ([]byte, error) {
			calls++
			return []byte(`{"outcome":"accepted"}`), nil
		})
		old := rememberLifecycleButton(t, state, server)
		unlock, err := state.acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan *mcp.CallToolResult, 1)
		go func() {
			r, err := client.CallTool(t.Context(), pressArgs(old))
			if err != nil {
				t.Error(err)
			}
			result <- r
		}()
		synctest.Wait()
		changed := true
		state.check = func(context.Context) (bool, error) { was := changed; changed = false; return was, nil }
		unlock()
		if r := <-result; r == nil {
			t.Fatal("missing response")
		} else {
			expectStale(t, r)
		}
		if calls != 0 {
			t.Fatal("queued stale press dispatched")
		}
		requireAcceptedLifecyclePress(t, client, rememberLifecycleButton(t, state, server))
		if calls != 1 {
			t.Fatal("a fresh observation did not restore exactly one dispatch")
		}
	})
}

func TestSessionCheckCannotExtendLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := new(mcp.ServerSession)
		state := &observations{gate: make(chan struct{}, 1), check: func(context.Context) (bool, error) {
			time.Sleep(snapshotTTL)
			return false, nil
		}}
		ref := rememberLifecycleButton(t, state, owner)
		_, _, err := state.runAction(t.Context(), func(context.Context, string, []byte) ([]byte, error) {
			t.Fatal("expired press dispatched")
			return nil, nil
		}, owner, ref, actionPress, actionPayload{})
		if !errors.Is(err, errStaleSnapshot) {
			t.Fatal(err)
		}
	})
}

func testSessionWatchRecovery(t *testing.T, helper string) {
	dir := t.TempDir()
	t.Setenv("MAKC_DESKTOP_PROTOCOL_FIXTURE", dir)
	w := &sessionWatch{helper: helper}
	t.Cleanup(w.close)
	check := func() {
		t.Helper()
		if changed, err := w.changed(t.Context()); err != nil || changed {
			t.Fatalf("expected healthy monitor: %v, %v", changed, err)
		}
	}
	check()
	for _, marker := range []string{"session-invalid", "session-stall"} {
		if err := os.WriteFile(filepath.Join(dir, marker), nil, 0600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		_, err := w.changed(ctx)
		cancel()
		want := errSessionWatch
		if marker == "session-stall" {
			want = context.DeadlineExceeded
		}
		if !errors.Is(err, want) || w.cmd != nil {
			t.Fatalf("%s: check = %v, want %v and a closed pipe", marker, err, want)
		}
		check()
	}
	w.close()
	if _, err := w.changed(t.Context()); !errors.Is(err, errSessionWatch) {
		t.Fatal("closed monitor restarted")
	}
}
