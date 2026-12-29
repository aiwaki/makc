package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRejectedTextRevokesQueuedPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := new(mcp.ServerSession)
		state := observations{gate: make(chan struct{}, 1), check: stableSession, latest: &snapshot{
			owner: owner, id: "dialog", expires: time.Now().Add(snapshotTTL),
			elements: map[string]elementAction{
				"name": {id: "filename", kind: actionSetText},
				"save": {id: "submit", kind: actionPress},
			},
		}}
		release := make(chan struct{})
		var calls atomic.Int32
		dispatch := func(_ context.Context, mode string, _ []byte) ([]byte, error) {
			calls.Add(1)
			if mode != "--set-text" {
				t.Errorf("unexpected dispatch: %s", mode)
			}
			<-release
			return []byte(`{"outcome":"not_sent","next_tool":"private-marker"}`), nil
		}
		write, press := make(chan error, 1), make(chan error, 1)
		go func() {
			text := "private-marker"
			_, _, err := state.runAction(t.Context(), dispatch, owner, actionRef{"dialog", "name"}, actionSetText, actionPayload{Text: &text})
			write <- err
		}()
		synctest.Wait()
		// Save was authorized by the same snapshot, not by the outcome of the edit.
		go func() {
			_, _, err := state.runAction(t.Context(), dispatch, owner, actionRef{"dialog", "save"}, actionPress, actionPayload{})
			press <- err
		}()
		synctest.Wait()
		close(release)
		if err := <-write; err == nil || !strings.Contains(err.Error(), "text was not sent") || strings.Contains(err.Error(), "private-marker") {
			t.Fatal("expected a redacted text refusal")
		}
		if err := <-press; err == nil || !strings.Contains(err.Error(), "snapshot is not current") || calls.Load() != 1 {
			t.Fatal("the queued Save action was not revoked with the text reference")
		}
	})
}

func TestWindowsBackgroundCannotRetainActionFingerprint(t *testing.T) {
	target := windowSelection{123, "Fixture", 456, 789}
	options := windowsOptions{actionOptions: actionOptions{press: true}}
	const payload = `{
		"pid":123,"title":"Fixture","windowID":456,"processStartUS":789,
		"observedAt":"2026-01-02T03:04:05Z","focused":%t,"actionFingerprint":%q,
		"tree":{"nodes":[{"role":"ControlType.Window","depth":0},
		{"role":"ControlType.Button","depth":1,"enabled":true,"action":"press","elementID":"save"}]}
	}`
	decode := func(focused bool, fingerprint string) (windowsObservation, error) {
		return decodeWindowsObservation([]byte(fmt.Sprintf(payload, focused, fingerprint)), target, options)
	}
	fingerprint := strings.Repeat("a", 64)
	if _, err := decode(true, fingerprint); err != nil {
		t.Fatal(err)
	}
	// Focus can change after the helper scans the button but before it replies.
	if _, err := decode(false, fingerprint); err == nil {
		t.Fatal("accepted a foreground fingerprint on a background window")
	}
	background, err := decode(false, "")
	if err != nil {
		t.Fatal(err)
	}
	if background.Focused || len(background.Tree.Nodes) != 2 || background.Tree.Nodes[1].Action != "" || background.Tree.Nodes[1].Ref != "" {
		t.Fatal("background tree exposed a native action")
	}
}

func TestPressRevokedOnFocusLoss(t *testing.T) {
	var calls atomic.Int32
	state, server, client := connectActionLifecycle(t, func(_ context.Context, _ string, _ []byte) ([]byte, error) {
		calls.Add(1)
		return []byte(`{"outcome":"accepted"}`), nil
	})
	old := rememberLifecycleButton(t, state, server)
	if old.Ref == "" || old.SnapshotID == "" {
		t.Fatal("focused button had no press capability")
	}
	// A background observation must revoke the previous snapshot, even
	// when the window and control have not changed.
	unlock, err := state.acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	background := observation{metadata: metadata{WindowID: 1, StartedAt: 2, Focused: false}}
	state.remember(server, &background, time.Now().Add(snapshotTTL), actionOptions{press: true})
	unlock()
	if background.ActionStatus != "not_focused" || background.SnapshotID != "" {
		t.Fatalf("unexpected background authority: %+v", background.metadata)
	}
	rejectOld := func() {
		t.Helper()
		result, err := client.CallTool(t.Context(), pressArgs(old))
		if err != nil {
			t.Fatal(err)
		}
		expectStale(t, result)
		if calls.Load() != 0 {
			t.Fatal("a stale press reached the native dispatcher")
		}
	}
	rejectOld()
	fresh := rememberLifecycleButton(t, state, server)
	rejectOld()
	requireAcceptedLifecyclePress(t, client, fresh)
	if calls.Load() != 1 {
		t.Fatalf("fresh press dispatched %d times", calls.Load())
	}
}

// Exercise the actual CLI and stdio dispatch table, not just tools/list.
// A client can call an unadvertised name directly.
func checkPackagedActionPermissions(t *testing.T, binary string, args []string) {
	t.Helper()
	actions := []struct{ flag, tool string }{
		{"--allow-press", "makc_press"},
		{"--allow-scroll", "makc_scroll"},
		{"--allow-set-text", "makc_set_text"},
	}
	for mask := 0; mask < 1<<len(actions); mask++ {
		t.Run(fmt.Sprintf("permissions_%03b", mask), func(t *testing.T) {
			// t.Context is canceled before cleanup, which kills the server
			// before the client can close its stdio session.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			t.Cleanup(cancel)
			flags := slices.Clone(args)
			want := []string{"makc_observe"}
			var disabled []string
			for i, action := range actions {
				if mask&(1<<i) != 0 {
					flags = append(flags, action.flag)
					want = append(want, action.tool)
				} else {
					disabled = append(disabled, action.tool)
				}
			}
			session := startPackagedDesktop(t, ctx, binary, flags, desktopVersion)
			list, err := session.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, tool := range list.Tools {
				got = append(got, tool.Name)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) || list.NextCursor != "" {
				t.Fatalf("packaged tools: got %v, want %v on a single page", got, want)
			}
			for _, name := range disabled {
				_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: struct{}{}})
				if err == nil || !strings.Contains(err.Error(), "unknown tool") {
					t.Fatalf("disabled tool %s reached dispatch: %v", name, err)
				}
			}
		})
	}
}
