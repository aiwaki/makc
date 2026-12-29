package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWindowsSnapshotMustMatchSelection(t *testing.T) {
	target := windowSelection{123, "Fixture", 456, 789}
	const payload = `{
		"pid":123,"title":"Fixture","windowID":456,"processStartUS":789,
		"observedAt":"2026-01-02T03:04:05.1234567Z",
		"tree":{"nodes":[{"role":"ControlType.Window","enabled":true,"depth":0},
		{"role":"ControlType.Button","label":"Example","enabled":true,"depth":1,"ref":"private-ref"}],"truncated":false}
	}`
	observation, err := decodeWindowsObservation([]byte(payload), target, windowsOptions{})
	snapshot := observation.windowsSnapshot
	if err != nil || len(snapshot.Tree.Nodes) != 2 || snapshot.ActionStatus != "read_only" {
		t.Fatalf("snapshot = %+v, %v", snapshot, err)
	}
	data, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(data), "private-ref") {
		t.Fatalf("unexpected tool output: %s (%v)", data, err)
	}
	for _, invalid := range []string{
		strings.Replace(payload, "456", "457", 1),
		strings.Replace(payload, "789", "790", 1),
		strings.Replace(payload, "Fixture", "Other title", 1),
		strings.Replace(payload, `"depth":0`, `"depth":1`, 1),
		strings.Replace(payload, `"depth":1`, `"depth":3`, 1),
		strings.Replace(payload, "ControlType.Button", "AXButton", 1),
	} {
		if _, err := decodeWindowsObservation([]byte(invalid), target, windowsOptions{}); err == nil {
			t.Errorf("accepted an invalid snapshot: %s", invalid)
		}
	}
	if _, err := decodeWindowsObservation([]byte(payload), target, windowsOptions{withScreenshot: true}); err == nil {
		t.Error("accepted a response without an image in screenshot mode")
	}
	unsolicited := strings.Replace(payload, `"tree":`, `"image":{"mimeType":"image/jpeg"},"tree":`, 1)
	if _, err := decodeWindowsObservation([]byte(unsolicited), target, windowsOptions{}); err == nil {
		t.Error("accepted a response with an unsolicited image")
	}
}

func TestWindowsModalRequiresOptInAndSameProcess(t *testing.T) {
	target := windowSelection{123, "Fixture", 456, 789}
	const payload = `{
		"pid":123,"title":"Modal","windowID":457,"processStartUS":789,
		"observedAt":"2026-01-02T03:04:05.1234567Z","focused":true,"owned_modal":true,
		"tree":{"nodes":[{"role":"ControlType.Window","enabled":true,"depth":0}],"truncated":false}
	}`
	options := windowsOptions{followOwnedModal: true}
	o, err := decodeWindowsObservation([]byte(payload), target, options)
	if err != nil || !o.OwnedModal || o.WindowID != 457 {
		t.Fatalf("modal observation = %+v, %v", o, err)
	}
	if _, err := decodeWindowsObservation([]byte(payload), target, windowsOptions{}); err == nil {
		t.Fatal("accepted a modal observation without opt-in")
	}
	for _, invalid := range []string{
		strings.Replace(payload, "123", "124", 1),
		strings.Replace(payload, "789", "790", 1),
		strings.Replace(payload, "457", "456", 1),
		strings.Replace(payload, `"focused":true`, `"focused":false`, 1),
		strings.Replace(payload, `"owned_modal":true`, `"owned_modal":false`, 1),
	} {
		if _, err := decodeWindowsObservation([]byte(invalid), target, options); err == nil {
			t.Errorf("accepted an invalid modal observation: %s", invalid)
		}
	}
}

func TestWindowsTextRequiresOptInAndSingleLine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := newWindowsServer("must-not-run", windowSelection{123, "Fixture", 456, 789}, windowsOptions{
		actionOptions: actionOptions{setText: true},
	}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "windows-text-contract", Version: "1"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	catalog, err := session.ListTools(ctx, nil)
	if err != nil || len(catalog.Tools) != 2 || catalog.Tools[0].Name != "makc_observe" || catalog.Tools[1].Name != "makc_set_text" {
		t.Fatalf("unexpected text-only tool catalog: %+v (%v)", catalog, err)
	}
	for _, tt := range []struct{ text, message string }{
		{"two\r\nlines", "line breaks"},
		{"two\u2029paragraphs", "line breaks"},
		{"bad\x00text", "no NUL"},
		{strings.Repeat("\u03bb", 513), "at most 1024"},
		{"", "snapshot is not current"},
	} {
		r, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: "makc_set_text", Arguments: setTextInput{actionRef{"wrong", "unknown"}, tt.text},
		})
		if err != nil || !r.IsError || len(r.Content) != 1 ||
			!strings.Contains(r.Content[0].(*mcp.TextContent).Text, tt.message) {
			t.Errorf("expected %q without invoking the helper: %+v (%v)", tt.message, r, err)
		}
	}
}
