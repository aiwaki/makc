package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func runWindows() error {
	args := os.Args[1:]
	if slices.Equal(args, []string{"--protocol-version"}) {
		version := os.Getenv("MAKC_DESKTOP_TEST_PROTOCOL")
		if version == "" {
			version = "9"
		}
		fmt.Fprintln(os.Stdout, "makc-observe-windows-protocol", version)
		return nil
	}
	target := []string{"--pid", "123", "--window-id", "456", "--process-start", "789", "--title", "Protocol Fixture", "--offer-edit"}
	if len(args) < len(target)+1 || !slices.Equal(args[1:len(target)+1], target) {
		return errors.New("incorrect Windows fixture scope")
	}
	options := args[len(target)+1:]
	ownedModal := len(options) != 0 && options[0] == "--follow-owned-modal"
	window, title, modalTitle := uint32(456), "Protocol Fixture", ""
	if ownedModal {
		options = options[1:]
		window, title, modalTitle = 457, "Protocol Fixture Dialog", "Protocol Fixture Dialog"
	}
	dir := os.Getenv("MAKC_DESKTOP_PROTOCOL_FIXTURE")
	if !filepath.IsAbs(dir) {
		return errors.New("missing fixture directory")
	}
	fingerprint := strings.Repeat("a", 64)
	switch args[0] {
	case "--observe":
		if !slices.Equal(options, []string{"--image", "--offer-actions"}) {
			return errors.New("unexpected Windows observation flags")
		}
		var thumbnail bytes.Buffer
		if err := jpeg.Encode(&thumbnail, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
			return err
		}
		focused := true
		if _, err := os.Stat(filepath.Join(dir, "background")); err == nil {
			// A background owner cannot have an active owned modal.
			window, title, ownedModal = 456, "Protocol Fixture", false
			focused, fingerprint = false, ""
		}
		if _, err := os.Stat(filepath.Join(dir, "replacement")); err == nil {
			window++
			ownedModal = false
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"pid": 123, "windowID": window, "processStartUS": 789, "title": title, "owned_modal": ownedModal,
			"focused": focused, "observedAt": time.Now(), "actionFingerprint": fingerprint,
			"tree": map[string]any{"truncated": false, "nodes": []map[string]any{
				{"role": "ControlType.Window", "label": "Protocol Fixture", "enabled": true, "depth": 0},
				{"role": "ControlType.Edit", "label": "Plain field", "enabled": true, "depth": 1,
					"action": "set_text", "elementID": "private.fixture-edit"},
			}},
			"image": map[string]any{"width": 2, "height": 2, "mimeType": "image/jpeg", "data": thumbnail.Bytes()},
		})
	case "--set-text":
		var input struct {
			WindowID    uint32  `json:"windowID"`
			StartedAt   uint64  `json:"processStartUS"`
			ModalTitle  string  `json:"modalTitle"`
			Fingerprint string  `json:"fingerprint"`
			ElementID   string  `json:"elementID"`
			ExpiresAtMS int64   `json:"expiresAtMS"`
			Text        *string `json:"text"`
		}
		reader := json.NewDecoder(os.Stdin)
		reader.DisallowUnknownFields()
		if err := reader.Decode(&input); err != nil {
			return err
		}
		remaining := time.Until(time.UnixMilli(input.ExpiresAtMS))
		if len(options) != 0 || input.WindowID != window || input.StartedAt != 789 || input.ModalTitle != modalTitle ||
			input.Fingerprint != fingerprint || input.ElementID != "private.fixture-edit" || input.Text == nil ||
			remaining <= 0 || remaining > 45*time.Second {
			return errors.New("incorrect Windows action binding")
		}
		if *input.Text == "fixture-only secret" {
			return fmt.Errorf("could not write %q", *input.Text)
		}
		if *input.Text == "fixture-only rejected" {
			return json.NewEncoder(os.Stdout).Encode(map[string]string{"outcome": "not_sent"})
		}
		ledger, err := os.OpenFile(filepath.Join(dir, "windows-writes.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer ledger.Close()
		if err := json.NewEncoder(ledger).Encode(*input.Text); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"outcome": "verified"})
	default:
		return errors.New("unexpected Windows operation")
	}
}
