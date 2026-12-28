package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
