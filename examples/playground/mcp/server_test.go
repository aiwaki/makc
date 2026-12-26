package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc/scenario"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func testBinary(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("MAKC_MCP_BINARY"); path != "" {
		path, err := filepath.Abs(path)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(t.TempDir(), "makc-mcp")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-mod=readonly", "-o", path, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, out)
	}
	return path
}

// The SDK sends cancellation asynchronously after CallTool returns. Wait
// for the write, not a server response (a canceled call may have none).
type observedTransport struct {
	mcp.Transport
	canceled chan error
}

func (t *observedTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &observedConnection{conn, t}, nil
}

type observedConnection struct {
	mcp.Connection
	transport *observedTransport
}

func (c *observedConnection) Write(ctx context.Context, msg jsonrpc.Message) error {
	err := c.Connection.Write(ctx, msg)
	if req, ok := msg.(*jsonrpc.Request); ok && req.Method == "notifications/cancelled" {
		select {
		case c.transport.canceled <- err:
		default:
		}
	}
	return err
}

func TestBinaryStdio(t *testing.T) {
	binary := testBinary(t)
	t.Run("version", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "makc-mcp "+version {
			t.Fatalf("version: %q (%v)", out, err)
		}
	})
	t.Run("protocol", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		client := mcp.NewClient(&mcp.Implementation{Name: "makc-compat", Version: "1"}, nil)
		transport := &observedTransport{Transport: &mcp.CommandTransport{Command: cmd}, canceled: make(chan error, 1)}
		session, err := client.Connect(ctx, transport, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := session.Close(); err != nil {
				t.Error(err)
			}
			if stderr.Len() != 0 {
				t.Errorf("unexpected stderr: %s", &stderr)
			}
		}()
		init := session.InitializeResult()
		if init.ServerInfo.Name != "makc-mcp" || init.ServerInfo.Version != version || init.ProtocolVersion == "" {
			t.Fatalf("initialize: %+v", init)
		}
		catalog, err := session.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		schemas := make(map[string]*jsonschema.Resolved)
		inputs := make(map[string]*jsonschema.Resolved)
		var names []string
		for _, tool := range catalog.Tools {
			names = append(names, tool.Name)
			var input jsonschema.Schema
			readJSON(t, tool.InputSchema, &input)
			inputs[tool.Name], err = input.Resolve(nil)
			if err != nil {
				t.Fatalf("%s input schema: %v", tool.Name, err)
			}
			for _, invalid := range []string{
				`{"scenario":{"version":1,"steps":[],"fault":null}}`,
				`{"scenario":{"version":1,"steps":[{"kind":"pause","delayMs":0,"x":1}]}}`,
			} {
				var value any
				if err := json.Unmarshal([]byte(invalid), &value); err != nil {
					t.Fatal(err)
				}
				if inputs[tool.Name].Validate(value) == nil {
					t.Fatalf("%s advertised invalid input %s", tool.Name, invalid)
				}
			}
			var schema jsonschema.Schema
			readJSON(t, tool.OutputSchema, &schema)
			resolved, err := schema.Resolve(nil)
			if err != nil {
				t.Fatalf("%s output schema: %v", tool.Name, err)
			}
			schemas[tool.Name] = resolved
		}
		slices.Sort(names)
		if !slices.Equal(names, []string{"makc_dry_run", "makc_simulate", "makc_validate"}) {
			t.Fatalf("tools/list: %v", names)
		}
		call := func(t *testing.T, name, args string, wantError bool) any {
			t.Helper()
			if !wantError {
				var value any
				if err := json.Unmarshal([]byte(args), &value); err != nil {
					t.Fatal(err)
				}
				if err := inputs[name].Validate(value); err != nil {
					t.Fatalf("%s input schema: %v", name, err)
				}
			}
			got, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
			if err != nil {
				t.Fatalf("tools/call %s: %v", name, err)
			}
			// The SDK retains JSON numbers as json.Number; the schema validator
			// expects the value types produced by encoding/json without UseNumber.
			var content any
			readJSON(t, got.StructuredContent, &content)
			if err := schemas[name].Validate(content); err != nil {
				t.Fatalf("%s result fails its advertised schema: %v (%+v)", name, err, got.StructuredContent)
			}
			if len(got.Content) != 1 {
				t.Fatalf("expected one text summary: %+v", got)
			}
			summary, ok := got.Content[0].(*mcp.TextContent)
			if got.IsError != wantError || !ok || summary.Text == "" {
				t.Fatalf("%s result: %+v", name, got)
			}
			data, err := json.Marshal(got)
			if err != nil || len(data) > 32768 || bytes.Contains(data, []byte("private sample")) {
				t.Fatalf("result too large, leaked input text, or invalid: %d bytes, %v", len(data), err)
			}
			return got.StructuredContent
		}

		t.Run("shared Playground fixture", func(t *testing.T) {
			doc, err := os.ReadFile("../testdata/corner-replay.json")
			if err != nil {
				t.Fatal(err)
			}
			var got result[dryRun]
			readJSON(t, call(t, "makc_dry_run", argsFor(string(doc), ""), false), &got)
			p := got.Data
			if !got.OK || p.StepCount != 6 || p.EventCount != 3 || p.PauseMS != 1360 ||
				len(p.Requirements) != 1 || p.Requirements[0] != "absolute-move" || p.Steps != nil {
				t.Fatalf("unexpected plan: %+v", p)
			}
		})
		t.Run("pages and analysis limits", func(t *testing.T) {
			doc := scenarioOf(strings.TrimSuffix(strings.Repeat(`{"kind":"pause","delayMs":5000},`, 1024), ","))
			for _, tt := range []struct{ offset, count, next int }{
				{0, 50, 50}, {50, 50, 100}, {1000, 24, -1}, {1024, 0, -1}, {2000, 0, -1},
			} {
				var got result[dryRun]
				readJSON(t, call(t, "makc_dry_run", argsFor(doc, ",\"step_offset\":"+strconv.Itoa(tt.offset)), false), &got)
				p := got.Data
				if p.StepCount != 1024 || p.PauseMS != 5120000 || p.Steps == nil || len(*p.Steps) != tt.count {
					t.Fatalf("page %d: %+v", tt.offset, p)
				}
				if tt.next == -1 && p.NextOffset != nil || tt.next >= 0 && (p.NextOffset == nil || *p.NextOffset != tt.next) {
					t.Fatalf("page %d next offset: %v", tt.offset, p.NextOffset)
				}
				for i, step := range *p.Steps {
					if step.StepIndex != tt.offset+i || step.Kind != "pause" || step.StartMS != int64(tt.offset+i)*5000 || step.PauseMS != 5000 || step.EventCount != 0 {
						t.Fatalf("page %d row: %+v", tt.offset, step)
					}
				}
			}
			call(t, "makc_validate", argsFor(doc, ""), false)
			doc = scenarioOf(strings.TrimSuffix(strings.Repeat(`{"kind":"pause","delayMs":5000},`, 4), ","))
			call(t, "makc_validate", argsFor(doc, ""), false)
			var failure result[simulation]
			readJSON(t, call(t, "makc_simulate", argsFor(doc, ""), true), &failure)
			if !strings.Contains(failure.Error.Message, "15 seconds") {
				t.Fatalf("simulation error: %+v", failure.Error)
			}
			for _, limit := range []struct {
				tool string
				size int
			}{{"makc_validate", scenario.MaxAnalysisScenarioBytes}, {"makc_simulate", scenario.MaxScenarioBytes}} {
				// Keep the padding inside a valid JSON string: the SDK compacts whitespace.
				left, right := `{"kind":"key","action":"tap","key":"a`, `"}`
				padding := strings.Repeat(" ", limit.size-len(scenarioOf(left+right)))
				call(t, limit.tool, argsFor(scenarioOf(left+padding+right), ""), false)
				call(t, limit.tool, argsFor(scenarioOf(left+padding+"x"+right), ""), true)
			}
		})
		t.Run("zero-based diagnostics and bounded warnings", func(t *testing.T) {
			for _, tt := range []struct {
				tool, args, message string
				step                int
			}{
				{"makc_validate", argsFor(`{"version":2,"steps":[]}`, ""), "version 1", -1},
				{"makc_validate", argsFor(`{"version":1,"steps":[],"extra":false}`, ""), "unknown field", -1},
				{"makc_validate", argsFor(scenarioOf(`{"kind":"move","z":0}`), ""), "unknown field", 0},
				{"makc_validate", argsFor(scenarioOf(`{"kind":"move","x":0,"y":0},{"kind":"pause","delayMs":5001}`), ""), "0 to 5000", 1},
				{"makc_validate", argsFor(scenarioOf(strings.Repeat(`{"kind":"pause","delayMs":0},`, 1024)+`{"kind":"pause","delayMs":0}`), ""), "1024 steps", -1},
				{"makc_validate", argsFor(scenarioOf(""), ",\"step_offset\":0"), "only supported", -1},
				{"makc_dry_run", argsFor(scenarioOf(""), ",\"step_offset\":-1"), "nonnegative integer", -1},
				{"makc_simulate", argsFor(scenarioOf(strings.Repeat(`{"kind":"pause","delayMs":0},`, 64)+`{"kind":"pause","delayMs":0}`), ""), "64 steps", -1},
				{"makc_simulate", `{"scenario":{"version":1,"steps":[],"fault":{"unexpected":1}}}`, "unknown field", -1},
			} {
				var got result[validation]
				readJSON(t, call(t, tt.tool, tt.args, true), &got)
				d := got.Error
				if got.OK || got.Data != nil || !strings.Contains(d.Message, tt.message) ||
					tt.step < 0 && d.StepIndex != nil || tt.step >= 0 && (d.StepIndex == nil || *d.StepIndex != tt.step) {
					t.Fatalf("%s: %+v, want %q at %d", tt.tool, d, tt.message, tt.step)
				}
			}
			doc := scenarioOf(`{"kind":"text","text":"private sample"}` + strings.Repeat(`,{"kind":"key","action":"up","key":"a"}`, 20))
			var got result[validation]
			readJSON(t, call(t, "makc_validate", argsFor(doc, ""), false), &got)
			if got.Data.WarningCount != 20 || len(got.Data.Warnings) != 16 || got.Data.Warnings[0].StepIndex != 1 ||
				got.Data.Warnings[15].StepIndex != 16 {
				t.Fatalf("warnings: %+v", got.Data)
			}
		})
		t.Run("fault and client cancel keep the session reusable", func(t *testing.T) {
			const steps = `{"kind":"key","key":"a","action":"down"},{"kind":"mouse","button":"left","action":"click"},{"kind":"key","key":"a","action":"up"}`
			for _, tt := range []struct{ mode, outcome string }{{"partial", "failed"}, {"cancel", "canceled"}} {
				doc := `{"version":1,"steps":[` + steps + `],"fault":{"mode":"` + tt.mode + `","step":1,"accepted":1}}`
				var got result[simulation]
				readJSON(t, call(t, "makc_simulate", argsFor(doc, ""), false), &got)
				s := got.Data
				if !got.OK || s.Outcome != tt.outcome || s.FailedStep == nil || *s.FailedStep != 1 ||
					s.FailedEvent == nil || *s.FailedEvent != 1 || s.CompletedSteps != 1 || s.RecoveryAttempts != 2 || s.DeliveryUncertain ||
					s.Accepted != 2 || s.Released != 2 || len(s.Held) != 0 || s.ReleaseError != "" || s.Error == "" {
					t.Fatalf("simulation %s: %+v", tt.mode, s)
				}
				for _, release := range s.Attempts[2:] {
					if !release.Recovery || release.StepIndex != nil || release.Accepted != 1 {
						t.Fatalf("release attempt: %+v", release)
					}
				}
			}
			request, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			_, err := session.CallTool(request, &mcp.CallToolParams{Name: "makc_simulate", Arguments: json.RawMessage(argsFor(
				scenarioOf(`{"kind":"key","key":"a","action":"down"},{"kind":"pause","delayMs":5000},{"kind":"key","key":"a","action":"up"}`), ""))})
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("client cancellation: %v", err)
			}
			select {
			case err := <-transport.canceled:
				if err != nil {
					t.Fatalf("write cancellation: %v", err)
				}
			case <-ctx.Done():
				t.Fatal("client never sent the cancellation notification")
			}
			var next result[simulation]
			readJSON(t, call(t, "makc_simulate", argsFor(scenarioOf(`{"kind":"key","key":"a","action":"tap"}`), ""), false), &next)
			if next.Data.Outcome != "completed" || next.Data.FailedStep != nil || next.Data.Accepted != 2 || len(next.Data.Held) != 0 {
				t.Fatalf("next simulation: %+v", next.Data)
			}
		})
	})
	t.Run("oversized stdio frame", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary)
		cmd.Stdin = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping","params":{"padding":"` +
			strings.Repeat("x", frameSize) + "\"}}\n")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 ||
			stdout.Len() != 0 || !strings.Contains(stderr.String(), "stdio session ended") {
			t.Fatalf("oversized frame: err=%v, stdout=%q, stderr=%q", err, stdout.String(), stderr.String())
		}
	})
}

func TestSimulationPreservesSeparateReleaseError(t *testing.T) {
	out := simulationOf(scenario.Trace{
		Outcome: "failed", FailedStep: 0, Error: "short write", ReleaseError: "release failed", Held: []string{"Key A"},
	})
	if out.FailedStep == nil || *out.FailedStep != 0 || out.Error != "short write" ||
		out.ReleaseError != "release failed" || !slices.Equal(out.Held, []string{"Key A"}) {
		t.Fatalf("simulation: %+v", out)
	}
}

func TestSimulationReturnsWhenRequestIsCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := simulate(ctx, arguments{Scenario: json.RawMessage(scenarioOf(`{"kind":"pause","delayMs":5000}`))}, 0)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) >= 4*time.Second {
		t.Fatalf("simulate did not honor request context: %v after %v", err, time.Since(start))
	}
}

func readJSON(t *testing.T, from any, into any) {
	t.Helper()
	data, err := json.Marshal(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("decode: %v (%s)", err, data)
	}
}

func scenarioOf(steps string) string   { return `{"version":1,"steps":[` + steps + `]}` }
func argsFor(doc, extra string) string { return `{"scenario":` + doc + extra + `}` }
