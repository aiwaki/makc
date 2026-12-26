package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Inspect the complete tool result (summary and structured content), not
// only the trace. Exercise the same handlers as the stdio process.
func TestSecurityScenarioTextRedaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var logs bytes.Buffer
	const marker = "private-text-canary-93"
	defer func() {
		if bytes.Contains(logs.Bytes(), []byte(marker)) {
			t.Fatal("scenario text leaked to logs")
		}
	}()
	server := newServer(slog.New(slog.NewTextHandler(&logs, nil)))
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "redaction-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	const step = `{"kind":"text","text":"` + marker + `"}`
	valid := scenarioOf(step)
	invalid := scenarioOf(`{"kind":"text","text":"` + marker + strings.Repeat("x", 257) + `"}`)
	for _, tt := range []struct {
		tool, doc, extra, outcome string
		isError                   bool
	}{
		{"makc_validate", valid, "", "", false},
		{"makc_dry_run", valid, `,"step_offset":0`, "", false},
		{"makc_simulate", valid, "", "completed", false},
		{"makc_simulate", `{"version":1,"steps":[` + step + `],"fault":{"mode":"partial","step":0,"accepted":0}}`, "", "failed", false},
		{"makc_simulate", `{"version":1,"steps":[` + step + `],"fault":{"mode":"cancel","step":0,"accepted":1}}`, "", "canceled", false},
		{"makc_validate", invalid, "", "", true},
		{"makc_dry_run", invalid, "", "", true},
		{"makc_simulate", invalid, "", "", true},
	} {
		got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tt.tool, Arguments: json.RawMessage(argsFor(tt.doc, tt.extra))})
		if err != nil || got == nil || got.IsError != tt.isError || got.StructuredContent == nil || len(got.Content) != 1 {
			t.Fatalf("%s: wrong result envelope", tt.tool)
		}
		raw, err := json.Marshal(got)
		if err != nil || bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("%s: malformed result or text disclosure", tt.tool)
		}
		if tt.outcome != "" {
			var res result[simulation]
			readJSON(t, got.StructuredContent, &res)
			if res.Data == nil || res.Data.Outcome != tt.outcome {
				t.Fatalf("expected %s simulation", tt.outcome)
			}
		}
	}
}
