package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const snapshotTTL = 45 * time.Second

// One percentage point, plus one ULP at 1 for subtraction of two rounded
// fractions in [0,1]. Keep in sync with the Swift and Windows helpers.
const scrollTolerance = 0.01 + 0x1p-52

type actionKind string

const (
	actionPress   actionKind = "press"
	actionSetText actionKind = "set_text"
	actionScroll  actionKind = "scroll"
)

type actionOptions struct {
	press   bool
	setText bool
	scroll  bool
}

func (o actionOptions) allows(kind actionKind) bool {
	switch kind {
	case actionPress:
		return o.press
	case actionSetText:
		return o.setText
	case actionScroll:
		return o.scroll
	default:
		return false
	}
}

type actionRef struct {
	SnapshotID string `json:"snapshot_id" jsonschema:"ID of the latest observation."`
	Ref        string `json:"ref" jsonschema:"Element reference with the matching action from that observation."`
}

type setTextInput struct {
	actionRef
	Text string `json:"text" jsonschema:"Replacement text of at most 1024 UTF-8 bytes. An empty string clears the field."`
}

type scrollInput struct {
	actionRef
	Position float64 `json:"position" jsonschema:"Vertical scroll position from 0 (top) to 1 (bottom)."`
}

type actionPayload struct {
	Text     *string  `json:"text,omitempty"`
	Position *float64 `json:"position,omitempty"`
}

type nativeAction struct {
	WindowID    uint32 `json:"windowID"`
	StartedAt   uint64 `json:"processStartUS"`
	ModalTitle  string `json:"modalTitle,omitempty"`
	Fingerprint string `json:"fingerprint"`
	ElementID   string `json:"elementID"`
	ExpiresAtMS int64  `json:"expiresAtMS"`
	actionPayload
}

type actionReceipt struct {
	Outcome  string   `json:"outcome"`
	Position *float64 `json:"position,omitempty"`
	NextTool string   `json:"next_tool" jsonschema:"Observe again before another action. Never automatically repeat an ambiguous dispatch."`
}

type actionDispatch func(context.Context, string, []byte) ([]byte, error)

type elementAction struct {
	id   string
	kind actionKind
}

type snapshot struct {
	owner    *mcp.ServerSession
	id       string
	expires  time.Time
	binding  nativeAction
	elements map[string]elementAction
}

// The gate serializes observations and actions, including the native call.
type observations struct {
	gate   chan struct{}
	check  sessionCheck
	latest *snapshot
	page   *pageBinding
}

func (s *observations) acquire(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case s.gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-s.gate
			return nil, err
		}
		return func() { <-s.gate }, nil
	}
}

func (s *observations) remember(owner *mcp.ServerSession, o *observation, expires time.Time, options actionOptions) {
	s.latest = nil
	switch {
	case !options.press && !options.setText && !options.scroll:
		o.ActionStatus = "read_only"
		return
	case !o.Focused:
		o.ActionStatus = "not_focused"
		return
	case o.Tree.Truncated:
		o.ActionStatus = "incomplete_tree"
		return
	case o.Fingerprint == "":
		o.ActionStatus = "tree_changed"
		return
	}
	elements := make(map[string]elementAction)
	for i, entry := range o.NativeTree.Nodes {
		if !options.allows(entry.Action) || entry.Enabled == nil || !*entry.Enabled ||
			entry.ElementID == "" || len(entry.ElementID) > 256 {
			continue
		}
		if entry.Action == actionScroll && (entry.ScrollPosition == nil || !validScrollPosition(*entry.ScrollPosition)) {
			continue
		}
		ref := rand.Text()
		o.Tree.Nodes[i].Ref = ref
		o.Tree.Nodes[i].Action = entry.Action
		elements[ref] = elementAction{id: entry.ElementID, kind: entry.Action}
	}
	if len(elements) == 0 {
		o.ActionStatus = "no_targets"
		return
	}
	s.latest = &snapshot{
		owner: owner, id: rand.Text(), expires: expires, elements: elements,
		binding: nativeAction{WindowID: o.WindowID, StartedAt: o.StartedAt,
			Fingerprint: o.Fingerprint},
	}
	o.SnapshotID, o.ExpiresAt = s.latest.id, &expires
	o.ActionStatus = "ready"
}

var errStaleSnapshot = errors.New("the snapshot is not current; observe the selected window again")

func (s *observations) take(owner *mcp.ServerSession, input actionRef, kind actionKind, now time.Time) (nativeAction, error) {
	latest := s.latest
	if latest == nil || latest.owner != owner || latest.id != input.SnapshotID || !now.Before(latest.expires) {
		return nativeAction{}, errStaleSnapshot
	}
	element, ok := latest.elements[input.Ref]
	if !ok || element.kind != kind {
		return nativeAction{}, errors.New("the element reference does not allow this action")
	}
	// Consume before calling the native helper. An ambiguous timeout is never retried.
	s.latest = nil
	s.page = nil
	request := latest.binding
	request.ExpiresAtMS = latest.expires.UnixMilli()
	request.ElementID = element.id
	return request, nil
}

func addPressTool(server *mcp.Server, dispatch actionDispatch, state *observations) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "makc_press",
		Description: "Press one enabled accessible button in the selected foreground window. Requires a ref from the latest observation. Observe the window again to verify the result.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input actionRef) (*mcp.CallToolResult, actionReceipt, error) {
		return state.runAction(ctx, dispatch, req.Session, input, actionPress, actionPayload{})
	})
}

func addSetTextTool(server *mcp.Server, dispatch actionDispatch, state *observations, singleLine bool) {
	server.AddReceivingMiddleware(guardTextArguments)
	description := "Replace the contents of one editable, non-secure text field in the selected foreground window. Requires a set_text ref from the latest observation. Does not submit the field."
	if singleLine {
		description += " The replacement cannot contain line breaks."
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "makc_set_text",
		Description: description,
	}, func(ctx context.Context, req *mcp.CallToolRequest, input setTextInput) (*mcp.CallToolResult, actionReceipt, error) {
		if !validActionText(input.Text) {
			return nil, actionReceipt{}, errors.New("text must contain at most 1024 UTF-8 bytes and no NUL")
		}
		if singleLine && strings.ContainsAny(input.Text, "\r\n\v\f\u0085\u2028\u2029") {
			return nil, actionReceipt{}, errors.New("the text replacement cannot contain line breaks on Windows")
		}
		return state.runAction(ctx, dispatch, req.Session, input.actionRef, actionSetText, actionPayload{Text: &input.Text})
	})
}

func addScrollTool(server *mcp.Server, dispatch actionDispatch, state *observations) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "makc_scroll",
		Description: "Set the vertical position of one accessible scroll area in the selected foreground window. Requires a scroll ref from the latest observation.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input scrollInput) (*mcp.CallToolResult, actionReceipt, error) {
		if !validScrollPosition(input.Position) {
			return nil, actionReceipt{}, errors.New("position must be a number from 0 to 1")
		}
		return state.runAction(ctx, dispatch, req.Session, input.actionRef, actionScroll, actionPayload{Position: &input.Position})
	})
}

func validScrollPosition(position float64) bool {
	return !math.IsNaN(position) && position >= 0 && position <= 1
}

func validActionText(value string) bool {
	return utf8.ValidString(value) && len(value) <= 1024 && !strings.ContainsRune(value, 0)
}

func (s *observations) runAction(ctx context.Context, dispatch actionDispatch, owner *mcp.ServerSession, input actionRef, kind actionKind, payload actionPayload) (*mcp.CallToolResult, actionReceipt, error) {
	unlock, err := s.acquire(ctx)
	if err != nil {
		return nil, actionReceipt{}, err
	}
	defer unlock()
	request, err := s.take(owner, input, kind, time.Now())
	if err != nil {
		return nil, actionReceipt{}, err
	}
	request.actionPayload = payload
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, actionReceipt{}, err
	}
	var mode string
	switch kind {
	case actionPress:
		mode = "--press"
	case actionSetText:
		mode = "--set-text"
	case actionScroll:
		mode = "--scroll"
	default:
		return nil, actionReceipt{}, errors.New("invalid native action type")
	}
	if err := s.checkSession(ctx, errStaleSnapshot); err != nil {
		return nil, actionReceipt{}, err
	}
	if time.Now().UnixMilli() >= request.ExpiresAtMS {
		return nil, actionReceipt{}, errStaleSnapshot
	}
	out, err := dispatch(ctx, mode, raw)
	if err != nil {
		return nil, actionReceipt{}, fmt.Errorf("no confirmed action result; observe again before taking another action: %w", err)
	}
	var receipt actionReceipt
	if err := json.Unmarshal(out, &receipt); err != nil {
		return nil, actionReceipt{}, errors.New("invalid native action receipt; observe again before taking another action")
	}
	if receipt.Position != nil && (kind != actionScroll || !validScrollPosition(*receipt.Position)) {
		return nil, actionReceipt{}, errors.New("invalid native scroll position; observe again before taking another action")
	}
	if kind == actionSetText && receipt.Outcome == "not_sent" {
		return nil, actionReceipt{}, errors.New("text was not sent: the window, focus or field could not be verified; observe again with makc_observe")
	}
	if kind == actionScroll && receipt.Outcome == "verified" {
		if receipt.Position == nil || payload.Position == nil || math.Abs(*receipt.Position-*payload.Position) > scrollTolerance {
			return nil, actionReceipt{}, errors.New("native scroll position does not confirm the requested position; observe again before taking another action")
		}
	}
	summary := actionSummary(kind, receipt.Outcome)
	if summary == "" {
		return nil, actionReceipt{}, errors.New("invalid native action outcome; observe again before taking another action")
	}
	// Dispatch consumes the snapshot regardless of what the helper reports.
	receipt.NextTool = "makc_observe"
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: summary}}}, receipt, nil
}

func actionSummary(kind actionKind, outcome string) string {
	switch {
	case outcome == "unknown":
		return "The action may already have happened. Do not retry automatically. Call makc_observe to check the window."
	case kind == actionPress && outcome == "accepted":
		return "Accessibility accepted the press. Observe again to verify its effect."
	case kind == actionSetText && outcome == "unverified":
		return "Accessibility accepted the text change, but its exact value could not be verified."
	case kind == actionSetText && outcome == "verified":
		return "The selected field contains the exact replacement text."
	case kind == actionScroll && outcome == "verified":
		return "The selected scroll area reached the requested position."
	case kind == actionScroll && outcome == "unverified":
		return "Accessibility accepted the scroll, but the requested position could not be verified."
	}
	return ""
}
