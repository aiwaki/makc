package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type liveFixture struct {
	t       *testing.T
	ctx     context.Context
	scope   *windowScope
	bundle  string
	session *mcp.ClientSession
}

func startLiveFixture(t *testing.T, title, executable, stdin string, flags ...string) *liveFixture {
	t.Helper()
	f, binary := launchFixture(t, title, executable, stdin)
	args := []string{"--helper", f.scope.helper, "--pid", strconv.Itoa(f.scope.pid), "--title", title}
	f.session = connectLive(t, f.ctx, binary, append(args, flags...)...)
	return f
}

func launchFixture(t *testing.T, title, executable, stdin string) (*liveFixture, string) {
	t.Helper()
	dir := os.Getenv("MAKC_DESKTOP_LIVE_BIN")
	if dir == "" {
		t.Skip("set MAKC_DESKTOP_LIVE_BIN to run the native fixtures in a logged-in macOS session")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	t.Cleanup(cancel)
	bundle := filepath.Join(dir, title+".app")
	app := exec.CommandContext(ctx, filepath.Join(bundle, "Contents", "MacOS", executable))
	app.Stdin = strings.NewReader(stdin)
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = app.Process.Kill()
		_ = app.Wait()
	})
	scope := &windowScope{helper: filepath.Join(dir, "makc-observe"), pid: app.Process.Pid, title: title}
	return &liveFixture{t: t, ctx: ctx, scope: scope, bundle: bundle}, filepath.Join(dir, "makc-desktop-mcp")
}

func connectLive(t *testing.T, ctx context.Context, binary string, args ...string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "makc-live-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: exec.CommandContext(ctx, binary, args...)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestLiveSelectWindow(t *testing.T) {
	f, binary := launchFixture(t, "makc Native Preview", "makc-native-preview", `[{"kind":"move","step":1,"x":150,"y":100}]`)
	var selection windowSelection
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		windows, err := listWindows(f.ctx, f.scope.helper, "dev.makc.playground-native")
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range windows {
			if w.PID == f.scope.pid && w.Title == f.scope.title {
				selection = w.windowSelection
				break
			}
		}
		if selection.valid() {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !selection.valid() {
		t.Fatal("the native test window did not appear in the filtered window list")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "selected.json")
	if err := saveWindowSelection(path, selection); err != nil {
		t.Fatal(err)
	}
	f.session = connectLive(t, f.ctx, binary, "--window-file", path)
	observed, result := f.read()
	if result.IsError || len(result.Content) != 2 || observed.WindowID != selection.WindowID || observed.StartedAt != selection.StartedAt {
		t.Fatalf("selected fixture was not observed: %+v", result)
	}
	for _, invalid := range []struct {
		s    windowSelection
		want string
	}{
		{windowSelection{selection.PID, selection.Title, selection.WindowID + 1, selection.StartedAt}, "selected window changed"},
		{windowSelection{selection.PID, selection.Title, selection.WindowID, selection.StartedAt + 1}, "selected process changed"},
	} {
		path := filepath.Join(dir, strconv.FormatUint(invalid.s.StartedAt, 10)+".json")
		if err := saveWindowSelection(path, invalid.s); err != nil {
			t.Fatal(err)
		}
		f.session = connectLive(t, f.ctx, binary, "--window-file", path)
		_, result := f.read()
		if !result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, invalid.want) {
			t.Fatalf("invalid identity should return only an error containing %q: %+v", invalid.want, result)
		}
	}
}

func (f *liveFixture) call(tool string, args any) *mcp.CallToolResult {
	f.t.Helper()
	r, err := f.session.CallTool(f.ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *liveFixture) read() (metadata, *mcp.CallToolResult) {
	f.t.Helper()
	r := f.call("makc_observe", struct{}{})
	var out metadata
	if !r.IsError {
		parseResult(f.t, r, &out)
	}
	return out, r
}

func (f *liveFixture) ready(label string, kind actionKind) actionRef {
	f.t.Helper()
	return findRef(f.readySnapshot(label, kind), label, kind)
}

func (f *liveFixture) readySnapshot(label string, kind actionKind) metadata {
	f.t.Helper()
	return f.readyObservation(func(out metadata) bool { return findRef(out, label, kind).Ref != "" })
}

func (f *liveFixture) readyObservation(ready func(metadata) bool) metadata {
	f.t.Helper()
	out, _ := f.readyCapture(ready)
	return out
}

func (f *liveFixture) readyCapture(ready func(metadata) bool) (metadata, *mcp.CallToolResult) {
	f.t.Helper()
	lastStatus := ""
	requestedFocus := false
	for until := time.Now().Add(35 * time.Second); time.Now().Before(until); {
		out, r := f.read()
		if !r.IsError && ready(out) {
			if len(r.Content) != 2 || r.Content[1].(*mcp.ImageContent).MIMEType != "image/jpeg" {
				f.t.Fatal("missing image content")
			}
			return out, r
		}
		status := "fixture is not focused; select its window in the foreground"
		if r.IsError {
			status = r.Content[0].(*mcp.TextContent).Text
			if strings.Contains(status, "desktop is locked") || strings.Contains(status, "permission is not granted") {
				f.t.Fatal(status)
			}
		} else if out.Focused {
			status = "the focused fixture is not ready: " + out.ActionStatus
		} else if !requestedFocus && f.bundle != "" {
			requestedFocus = true
			if output, err := exec.CommandContext(f.ctx, "open", "-a", f.bundle).CombinedOutput(); err != nil {
				f.t.Logf("could not activate the test fixture: %v: %s", err, output)
			}
		}
		if status != lastStatus {
			f.t.Log(status)
			lastStatus = status
		}
		time.Sleep(250 * time.Millisecond)
	}
	f.t.Fatalf("fixture was not ready for a scoped action: %s", lastStatus)
	return metadata{}, nil
}

func findRef(m metadata, label string, kind actionKind) actionRef {
	for _, n := range m.Tree.Nodes {
		if n.Label == label && n.Action == kind {
			return actionRef{m.SnapshotID, n.Ref}
		}
	}
	return actionRef{}
}

func (f *liveFixture) waitForLabel(label string, forbidden ...string) metadata {
	f.t.Helper()
	lastError := ""
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		out, r := f.read()
		if r.IsError {
			// A capture may fail while the fixture redraws. Retry only the read.
			lastError = r.Content[0].(*mcp.TextContent).Text
		} else {
			found := false
			for _, n := range out.Tree.Nodes {
				for _, rejected := range forbidden {
					if n.Label == rejected {
						f.t.Fatalf("fixture reported an unexpected state: %s", rejected)
					}
				}
				found = found || n.Label == label
			}
			if found {
				return out
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.t.Fatalf("fixture did not report %q; last observation error: %s", label, lastError)
	return metadata{}
}
