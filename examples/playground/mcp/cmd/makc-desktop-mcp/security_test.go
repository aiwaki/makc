package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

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
