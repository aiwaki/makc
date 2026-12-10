package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestChooseWindow(t *testing.T) {
	first := windowSelection{PID: 1, Title: "same\n\x1b[2J title", WindowID: 2, StartedAt: 3}
	second := windowSelection{PID: 1, Title: first.Title, WindowID: 4, StartedAt: 3}
	windows := []listedWindow{{first, "Fixture App"}, {second, "Fixture App"}}
	var menu bytes.Buffer
	got, err := chooseWindow(strings.NewReader("2\n"), &menu, windows)
	if err != nil || got != second {
		t.Fatalf("choice = %+v, %v", got, err)
	}
	if strings.ContainsRune(menu.String(), 0x1b) || !strings.Contains(menu.String(), `\n\x1b[2J`) {
		t.Fatalf("terminal control characters were not escaped: %q", menu.String())
	}
	for _, invalid := range []string{"", "\n", "0\n", "3\n", "1 2\n", strings.Repeat("1", 65) + "\n"} {
		if _, err := chooseWindow(strings.NewReader(invalid), &menu, windows); err == nil {
			t.Errorf("accepted invalid choice %q", invalid)
		}
	}
	if _, err := chooseWindow(strings.NewReader("1\n"), &menu, nil); err == nil {
		t.Error("accepted a choice without any listed windows")
	}
}

func TestWindowSelectionFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.json")
	want := windowSelection{100, "Fixture window", 200, 300}
	if err := saveWindowSelection(path, want); err != nil {
		t.Fatal(err)
	}
	other := want
	other.WindowID++
	if err := saveWindowSelection(path, other); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected new selection not to replace the old one: %v", err)
	}
	got, err := loadWindowSelection(path)
	if err != nil || got != want {
		t.Fatalf("read selection: %+v, %v", got, err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows files inherit ACLs from their directory, not POSIX mode bits.
	if runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
		t.Fatalf("selection is accessible to other users: %v", stat.Mode())
	}
	for _, notFile := range []string{"relative.json", dir} {
		if _, err := loadWindowSelection(notFile); err == nil {
			t.Errorf("accepted %q as a selection file", notFile)
		}
	}
	for _, payload := range []string{
		`{"pid":100,"title":"Fixture window","windowID":0,"processStartUS":300}`,
		`{"pid":100,"title":"Fixture window","windowID":200,"processStartUS":0}`,
		`{"pid":2147483648,"title":"Fixture window","windowID":200,"processStartUS":300}`,
		`{"pid":100,"title":"Fixture\u0000window","windowID":200,"processStartUS":300}`,
		`{"pid":100,"title":"Fixture window","windowID":200,"processStartUS":300,"app":"not persisted"}`,
		`{"pid":100,"title":"Fixture window","windowID":200,"processStartUS":300}{}`,
		`{"pid":100,"title":"Fixture window","windowID":200,"processStartUS":300}` + strings.Repeat(" ", maxSelectionFile),
	} {
		if err := os.WriteFile(path, []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadWindowSelection(path); err == nil {
			t.Errorf("accepted invalid selection %q", payload[:min(len(payload), 120)])
		}
	}
}

func TestWindowSelectionChecksOpenedDescriptor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.json")
	if err := saveWindowSelection(path, windowSelection{100, "Fixture window", 200, 300}); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) *os.File {
		t.Helper()
		file, err := openSelectionFile(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = file.Close() })
		return file
	}
	if err := validateSelectionFile(open(path), before); err != nil {
		t.Fatalf("the selected regular file should be valid: %v", err)
	}
	if err := validateSelectionFile(open(dir), before); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected a non-regular descriptor to be rejected: %v", err)
	}
	if compareSelectionIdentity {
		other := filepath.Join(dir, "other.json")
		if err := saveWindowSelection(other, windowSelection{100, "Different window", 201, 300}); err != nil {
			t.Fatal(err)
		}
		if err := validateSelectionFile(open(other), before); err == nil || !strings.Contains(err.Error(), "changed while opening") {
			t.Fatalf("expected an unexpected file identity to be rejected: %v", err)
		}
	}
}
