//go:build makc_smoke

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/pe"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Set by package-windows-smoke.sh. Neither digest comes from the unpacked kit.
var releaseSHA, fixtureSHA string

type smokeReport struct {
	Time          string
	Version       string
	Build         uint32
	NativeMachine string
	ArchiveSHA256 string
	Stage         string
	Result        string
}

var report = smokeReport{Version: desktopVersion, Stage: "startup", Result: "FAIL"}
var mode string

// Only the opt-in, standalone test binary gets this entry point. Never run
// unrelated tests or inherit test selectors from the caller.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 || len(os.Args) == 2 && os.Args[1] != "--preflight" && os.Args[1] != "--emulated" {
		fmt.Fprintln(os.Stderr, "Usage: makc-smoke.exe [--preflight|--emulated]")
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		mode = os.Args[1]
	}
	os.Args = []string{os.Args[0], "-test.run=^TestWindowsReleaseSmoke$", "-test.v"}
	report.Time = time.Now().UTC().Format(time.RFC3339)
	code := m.Run()
	if code == 0 && report.Stage == "complete" {
		switch mode {
		case "--preflight":
			report.Result = "PREFLIGHT_ONLY"
		case "--emulated":
			report.Result = "EMULATED_ONLY"
		default:
			report.Result = "PASS_NATIVE_X64"
		}
	} else {
		code = 1
	}
	fmt.Println(report.Result, "at", report.Stage)
	if err := writeReport(); err != nil {
		fmt.Fprintln(os.Stderr, "Cannot write report:", err)
		code = 1
	}
	if in, err := os.Stdin.Stat(); mode == "" && err == nil && in.Mode()&os.ModeCharDevice != 0 {
		fmt.Println("Press Enter to close.")
		fmt.Scanln()
	}
	os.Exit(code)
}

func writeReport() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(exe), "makc-result-*.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		f.Close()
		return err
	}
	fmt.Println("Report:", f.Name())
	return f.Close()
}

func TestWindowsReleaseSmoke(t *testing.T) {
	report.Stage = "architecture"
	report.Build = windows.RtlGetVersion().BuildNumber
	var process, native uint16
	if err := windows.IsWow64Process2(windows.CurrentProcess(), &process, &native); err != nil {
		t.Fatal(err)
	}
	report.NativeMachine = fmt.Sprintf("0x%04x", native)
	switch native {
	case pe.IMAGE_FILE_MACHINE_AMD64:
		report.NativeMachine = "AMD64"
		if mode == "--emulated" {
			t.Fatal("omit --emulated on a native x64 PC")
		}
	case pe.IMAGE_FILE_MACHINE_ARM64:
		report.NativeMachine = "ARM64"
		if mode == "" {
			t.Fatal("ARM64 is not native x64. Use --emulated for a separate diagnostic run only.")
		}
	default:
		t.Fatal("unsupported native CPU", report.NativeMachine)
	}
	t.Logf("Windows build %d, native machine %s", report.Build, report.NativeMachine)
	if report.Build < 22000 {
		t.Fatal("Windows 11 or later is required")
	}

	report.Stage = "verify package"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	support := filepath.Join(filepath.Dir(exe), "support")
	dir := t.TempDir()
	data := checkedFile(t, support, "makc-desktop-mcp-windows-amd64.zip", releaseSHA)
	report.ArchiveSHA256 = releaseSHA
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	// Only materialize the two named executables, never archive-supplied paths.
	for _, name := range []string{"makc-desktop-mcp.exe", "makc-observe-windows.exe"} {
		body, err := reader.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(body)
		body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const fixture = "makc-observe-test.exe"
	if err := os.WriteFile(filepath.Join(dir, fixture), checkedFile(t, support, fixture, fixtureSHA), 0700); err != nil {
		t.Fatal(err)
	}

	report.Stage = "server version"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	version, err := observerCommand(ctx, filepath.Join(dir, "makc-desktop-mcp.exe"), "--version").CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("server version check: %v", ctx.Err())
	}
	if err != nil || strings.TrimSpace(string(version)) != "makc-desktop-mcp "+report.Version {
		t.Fatalf("unexpected server version %q (%v)", version, err)
	}
	report.Stage = "helper protocol"
	if err := checkObserverProtocol(t.Context(), filepath.Join(dir, "makc-observe-windows.exe")); err != nil {
		t.Fatal(err)
	}
	report.Stage = "MCP startup"
	selection := filepath.Join(dir, "selection.json")
	if err := saveWindowSelection(selection, windowSelection{123, "Package startup fixture", 456, 789}); err != nil {
		t.Fatal(err)
	}
	if !t.Run("initialize", func(t *testing.T) {
		startPackagedDesktop(t, ctx, filepath.Join(dir, "makc-desktop-mcp.exe"), []string{"--window-file", selection}, report.Version)
	}) {
		t.Fatal("the packaged server and helper failed MCP initialization")
	}
	report.Stage = "fixture startup"
	probe, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	if err := observerCommand(probe, filepath.Join(dir, fixture), "--assert-no-console").Run(); err != nil {
		t.Fatalf("fixture startup: %v", err)
	}
	t.Logf("verified SHA-256, server %s and helper protocol %s", report.Version, windowsObserverProtocol)
	if mode != "--preflight" {
		fmt.Println("Keep the test window in front. Do not type or press Save.")
		t.Run("classic button", func(t *testing.T) {
			testWindowsOwnedModal(t, dir, "--classic-modal-fixture", "", func(name string) { report.Stage = "classic: " + name })
		})
		if t.Failed() {
			return
		}
		testWindowsOwnedModal(t, dir, "--owned-stock-save-fixture", t.TempDir(), func(name string) { report.Stage = name })
	}
	report.Stage = "complete"
}

func checkedFile(t *testing.T, dir, name, want string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != want {
		t.Fatalf("SHA-256 mismatch: %s; expected %s, got %s", name, want, got)
	}
	return data
}
