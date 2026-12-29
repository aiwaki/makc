// Command observer is the desktop MCP subprocess fixture. It never uses the OS UI.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func main() {
	if slices.Equal(os.Args[1:], []string{"--watch-session"}) {
		watchSession()
		return
	}
	if os.Getenv("MAKC_DESKTOP_TEST_OS") == "windows" {
		if err := runWindows(); err != nil {
			fmt.Fprintln(os.Stderr, "makc-observe-windows:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "makc-observe:", err)
		os.Exit(1)
	}
}

func watchSession() {
	dir := os.Getenv("MAKC_DESKTOP_PROTOCOL_FIXTURE")
	if !filepath.IsAbs(dir) {
		return
	}
	var request [1]byte
	for {
		if _, err := os.Stdin.Read(request[:]); err != nil || request[0] != '?' {
			return
		}
		reply := byte('.')
		if os.Remove(filepath.Join(dir, "session-changed")) == nil {
			reply = '!'
		}
		if os.Remove(filepath.Join(dir, "session-lost")) == nil {
			return
		}
		if os.Remove(filepath.Join(dir, "session-stall")) == nil {
			time.Sleep(10 * time.Second)
		}
		if os.Remove(filepath.Join(dir, "session-invalid")) == nil {
			reply = 'x'
		}
		if _, err := os.Stdout.Write([]byte{reply}); err != nil {
			return
		}
	}
}

func run() error {
	args := os.Args[1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		if os.Getenv("MAKC_DESKTOP_TEST_SLOW_PROBE") == "1" {
			time.Sleep(4 * time.Second)
		}
		version := os.Getenv("MAKC_DESKTOP_TEST_PROTOCOL")
		if version == "" {
			version = "4"
		}
		fmt.Fprintln(os.Stdout, "makc-observe-protocol", version)
		return nil
	}
	if slices.Equal(args, []string{"--list-windows", "--app", "Protocol Fixture"}) {
		return json.NewEncoder(os.Stdout).Encode([]map[string]any{
			{"pid": 123, "windowID": 456, "processStartUS": 789, "title": "Protocol Fixture", "app": "Protocol Fixture"},
		})
	}
	if len(args) < 5 || !slices.Equal(args[:4], []string{"--pid", "123", "--title", "Protocol Fixture"}) {
		return fmt.Errorf("incorrect fixture scope or unexpected command arguments")
	}
	dir := os.Getenv("MAKC_DESKTOP_PROTOCOL_FIXTURE")
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("missing fixture directory")
	}
	window := 456
	if _, err := os.Stat(filepath.Join(dir, "replacement")); err == nil {
		window++
	}
	args = args[4:]
	if len(args) >= 3 && strings.HasPrefix(args[0], "--window-id=") {
		if args[1] != "--process-start=789" {
			return fmt.Errorf("the selected process changed")
		}
		if args[0] != fmt.Sprintf("--window-id=%d", window) {
			return fmt.Errorf("the selected window changed")
		}
		args = args[2:]
	} else if _, err := os.Stat(filepath.Join(dir, "require-binding")); err == nil {
		return fmt.Errorf("native request has no pinned window identity")
	}
	fingerprint := strings.Repeat("a", 64)
	if _, err := os.Stat(filepath.Join(dir, "changed-tree")); err == nil {
		fingerprint = strings.Repeat("b", 64)
	}
	switch args[0] {
	case "--offer-actions":
		if os.Remove(filepath.Join(dir, "change-during-capture")) == nil {
			if err := os.WriteFile(filepath.Join(dir, "session-changed"), nil, 0600); err != nil {
				return err
			}
		}
		var thumbnail bytes.Buffer
		if err := jpeg.Encode(&thumbnail, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(dir, "truncated-image")); err == nil {
			// Remove the end-of-image marker without changing the dimensions.
			thumbnail.Truncate(thumbnail.Len() - 2)
		}
		nodes := []map[string]any{
			{"role": "AXButton", "label": "Button", "depth": 1, "enabled": true, "action": "press", "elementID": "private.button"},
			{"role": "AXTextField", "label": "Plain field", "depth": 1, "enabled": true, "action": "set_text", "elementID": "private.field"},
			{"role": "AXTextField", "label": "Password", "depth": 1, "enabled": true},
		}
		for len(nodes) < 130 {
			nodes = append(nodes, map[string]any{"role": "AXStaticText", "label": "Filler", "depth": 1})
		}
		nodes = append(nodes, map[string]any{"role": "AXTextField", "label": "Late field", "depth": 1,
			"enabled": true, "action": "set_text", "elementID": "private.late"})
		offset := 0
		if len(args) > 1 {
			if len(args) != 2 || args[1] != "--node-offset=128" {
				return fmt.Errorf("unexpected fixture node offset")
			}
			offset = 128
		}
		end := min(offset+128, len(nodes))
		actionFingerprint := fingerprint
		if _, err := os.Stat(filepath.Join(dir, "transient-tree")); err == nil {
			actionFingerprint = ""
		}
		page := map[string]any{
			"pid": 123, "windowID": window, "title": "Protocol Fixture", "processStartUS": 789,
			"observedAt": time.Now(), "focused": true, "treeFingerprint": fingerprint, "actionFingerprint": actionFingerprint,
			"node_offset": offset, "node_count": len(nodes),
			"tree":  map[string]any{"truncated": false, "nodes": nodes[offset:end]},
			"image": map[string]any{"width": 2, "height": 2, "mimeType": "image/jpeg", "data": thumbnail.Bytes()},
		}
		if end < len(nodes) {
			page["next_offset"] = end
		}
		return json.NewEncoder(os.Stdout).Encode(page)
	case "--set-text":
		var request struct {
			WindowID    uint32  `json:"windowID"`
			StartedAt   uint64  `json:"processStartUS"`
			Fingerprint string  `json:"fingerprint"`
			ElementID   string  `json:"elementID"`
			ExpiresAtMS int64   `json:"expiresAtMS"`
			Text        *string `json:"text"`
		}
		d := json.NewDecoder(os.Stdin)
		d.DisallowUnknownFields()
		if err := d.Decode(&request); err != nil {
			return err
		}
		remaining := time.Until(time.UnixMilli(request.ExpiresAtMS))
		if len(args) != 1 || request.WindowID != 456 || request.StartedAt != 789 || request.Fingerprint != fingerprint ||
			request.Text == nil || remaining <= 0 || remaining > 45*time.Second {
			return fmt.Errorf("incorrect action binding")
		}
		expectedElement := "private.field"
		if *request.Text == "fixture-only late page" {
			expectedElement = "private.late"
		}
		if request.ElementID != expectedElement {
			return fmt.Errorf("incorrect action binding")
		}
		ledger, err := os.OpenFile(filepath.Join(dir, "writes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer ledger.Close()
		if err := json.NewEncoder(ledger).Encode(*request.Text); err != nil {
			return err
		}
		if *request.Text == "fixture-only sensitive diagnostic" {
			return fmt.Errorf("the fixture did not confirm %q", *request.Text)
		}
		outcome := "verified"
		if *request.Text == "fixture-only ambiguous response" {
			outcome = "unknown"
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"outcome": outcome})
	default:
		return fmt.Errorf("unexpected native helper mode")
	}
}
