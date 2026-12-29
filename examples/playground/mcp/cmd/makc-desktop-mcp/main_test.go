package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestProtocolTimeout(t *testing.T) {
	for _, tt := range []struct {
		platform   string
		translated bool
		want       time.Duration
	}{
		{"darwin", false, 3 * time.Second},
		{"darwin", true, 15 * time.Second},
		{"windows", false, 10 * time.Second},
		{"linux", true, 3 * time.Second},
	} {
		if got := protocolTimeout(tt.platform, tt.translated); got != tt.want {
			t.Errorf("%s translated=%t: got %s, want %s", tt.platform, tt.translated, got, tt.want)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	if err := checkObserverProtocol(ctx, "must-not-run"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller deadline lost: %v", err)
	}
}

func TestBoundWindowCannotBeReplaced(t *testing.T) {
	s := windowScope{pid: 123, title: "Test"}
	const start = 1234567
	base := metadata{PID: 123, Title: "Test", WindowID: 456, StartedAt: start}
	for _, invalid := range []metadata{
		{PID: 124, Title: "Test", WindowID: 456, StartedAt: start},
		{PID: 123, Title: "Other", WindowID: 456, StartedAt: start},
		{PID: 123, Title: "Test", WindowID: 0, StartedAt: start},
	} {
		if err := s.bind(observation{metadata: invalid}); err == nil || s.windowID != 0 {
			t.Fatalf("bound invalid target: %+v", invalid)
		}
	}
	for range 2 {
		if err := s.bind(observation{metadata: base}); err != nil {
			t.Fatal(err)
		}
	}
	other := base
	other.WindowID++
	if err := s.bind(observation{metadata: other}); err == nil {
		t.Fatal("accepted replacement window")
	}
	other = base
	other.StartedAt = start + 1
	if err := s.bind(observation{metadata: other}); err == nil {
		t.Fatal("accepted reused process ID")
	}
}

func TestHelperOutputIsBounded(t *testing.T) {
	out := &limitedOutput{limit: 8}
	if _, err := io.Copy(out, io.LimitReader(strings.NewReader("12345678"), 8)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, io.LimitReader(strings.NewReader("9"), 1)); err == nil || out.buf.String() != "12345678" {
		t.Fatalf("limit not enforced: output=%q err=%v", out.buf.String(), err)
	}
}

func TestObserveDoesNotExposeTargetArguments(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	server := newServer(&windowScope{pid: 123, title: "Test", helper: "must-not-run"}, actionOptions{}, nil)
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "scope-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "makc_observe" {
		t.Fatalf("unexpected tool catalog: %v (%v)", list, err)
	}
	got, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "makc_observe", Arguments: map[string]any{"pid": 456, "title": "Another window"},
	})
	if err != nil || !got.IsError || len(got.Content) != 1 {
		t.Fatalf("expected tool error before launching the helper, got %+v (%v)", got, err)
	}
	message, ok := got.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(message.Text, "additional properties") {
		t.Fatalf("expected schema rejection, got %+v", got.Content[0])
	}
}
