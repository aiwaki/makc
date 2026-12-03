package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

func TestBackendIsExplicitOnEachPlatform(t *testing.T) {
	move := makc.SequencePlan{Requirements: []makc.SequenceRequirement{makc.SequenceAbsoluteMove}}
	for _, tt := range []struct {
		goos string
		want desktopBackend
	}{
		{"windows", desktopBackend{makc.MouseInjectionSendInput, makc.KeyboardInjectionSendInput, false}},
		{"darwin", desktopBackend{makc.MouseInjectionCGEvent, makc.KeyboardInjectionCGEvent, false}},
		{"linux", desktopBackend{makc.MouseInjectionXDGPortal, makc.KeyboardInjectionXDGPortal, true}},
	} {
		got, err := backendFor(tt.goos, move)
		if err != nil || got != tt.want {
			t.Errorf("%s: got %+v, %v; want %+v", tt.goos, got, err, tt.want)
		}
	}
	if got, err := backendFor("linux", makc.SequencePlan{}); err != nil || got.absolute {
		t.Errorf("no absolute mouse step: %+v, %v", got, err)
	}
}

func TestReviewAndPreflightBeforeOpen(t *testing.T) {
	for _, tt := range []struct {
		name, goos, input, want string
		steps                   []engine.Step
	}{
		{"declined", "windows", "no\n", "not confirmed", []engine.Step{{Kind: "mouse", Button: "left", Action: "click"}}},
		{"EOF", "darwin", "RUN", "not confirmed", []engine.Step{{Kind: "mouse", Button: "left", Action: "click"}}},
		{"unmatched", "darwin", "RUN\n", "unmatched-press", []engine.Step{{Kind: "key", Key: "a", Action: "down"}}},
		{"text on portal", "linux", "RUN\n", "does not support text", []engine.Step{{Kind: "text", Text: "hello"}}},
		{"unsupported OS", "freebsd", "RUN\n", "not supported", []engine.Step{{Kind: "key", Key: "a", Action: "tap"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			r := runner{input: strings.NewReader(tt.input), output: &out, open: neverOpen(t)}
			err := r.execute(context.Background(), tt.goos, tt.steps)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
			if tt.name == "declined" && !strings.Contains(out.String(), `Button "left": click`) {
				t.Fatalf("confirmation without a full review: %q", out.String())
			}
		})
	}
}

func TestRunConfirmedSequenceAndClose(t *testing.T) {
	client, recorder := makc.NewTestClient(nil)
	var out strings.Builder
	r := runner{input: strings.NewReader("RUN\r\n"), output: &out, open: func(_ context.Context, b desktopBackend) (desktopClient, error) {
		if b.mouse != makc.MouseInjectionSendInput || b.keyboard != makc.KeyboardInjectionSendInput {
			t.Errorf("unexpected backends: %+v", b)
		}
		if !strings.Contains(out.String(), `Text: "\x1bhello"`) || strings.Contains(out.String(), "\x1b") {
			t.Errorf("control characters were not quoted in review: %q", out.String())
		}
		return client, nil
	}}
	step := engine.Step{Kind: "text", Text: "\x1bhello"}
	if err := r.execute(context.Background(), "windows", []engine.Step{step}); err != nil {
		t.Fatal(err)
	}
	batches := recorder.Batches()
	if len(batches) != 1 || batches[0].Batch.Keyboard[0].Text != step.Text {
		t.Fatalf("reviewed and sent data differ: %+v", batches)
	}
	if _, err := client.Capabilities(context.Background()); err == nil {
		t.Fatal("client still open after execution")
	}
}

func TestRunDoesNotSendIfCapabilityMissing(t *testing.T) {
	client, recorder := makc.NewTestClient(nil)
	r := runner{input: strings.NewReader("RUN\n"), output: io.Discard, open: func(context.Context, desktopBackend) (desktopClient, error) {
		return limitedClient{client}, nil
	}}
	err := r.execute(context.Background(), "linux", []engine.Step{{Kind: "key", Key: "a", Action: "tap"}})
	if err == nil || !strings.Contains(err.Error(), "backend did not provide keys") || len(recorder.Batches()) != 0 {
		t.Fatalf("got %v and %+v", err, recorder.Batches())
	}
}

func TestRunPreservesPartialSendAndReleaseErrors(t *testing.T) {
	releaseErr := errors.New("release failed")
	var calls int
	client, _ := makc.NewTestClient(func(_ context.Context, b makc.TestBatch) (int, error) {
		calls++
		if calls == 1 {
			return 1, io.ErrShortWrite
		}
		return 0, releaseErr
	})
	r := runner{input: strings.NewReader("RUN\n"), output: io.Discard, open: func(context.Context, desktopBackend) (desktopClient, error) {
		return client, nil
	}}
	err := r.execute(context.Background(), "darwin", []engine.Step{{Kind: "mouse", Button: "left", Action: "click"}})
	var failure *makc.SequenceExecutionError
	if !errors.As(err, &failure) || !errors.Is(err, io.ErrShortWrite) || !errors.Is(err, releaseErr) ||
		!strings.Contains(err.Error(), "step 1:") || !strings.Contains(err.Error(), "\nRelease error:") || calls != 2 {
		t.Fatalf("got %v in %d calls", err, calls)
	}
}

func TestCancelAfterOpenBeforeSending(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client, recorder := makc.NewTestClient(nil)
	r := runner{
		input:    strings.NewReader("RUN\n"),
		output:   io.Discard,
		leadTime: time.Hour,
		open: func(context.Context, desktopBackend) (desktopClient, error) {
			cancel()
			return client, nil
		},
	}
	err := r.execute(ctx, "darwin", []engine.Step{{Kind: "key", Key: "a", Action: "tap"}})
	if !errors.Is(err, context.Canceled) || len(recorder.Batches()) != 0 {
		t.Fatalf("got %v and %+v", err, recorder.Batches())
	}
}

func TestGatedReplayWaitsForReleaseAndSendsNothingOnAbort(t *testing.T) {
	for _, signal := range []replaygate.Signal{replaygate.Release, replaygate.Abort} {
		t.Run(string(signal), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			gate := replaygate.Dir(t.TempDir())
			client, recorder := makc.NewTestClient(nil)
			r := runner{input: strings.NewReader("RUN\n"), output: io.Discard, gate: gate,
				open: func(context.Context, desktopBackend) (desktopClient, error) { return client, nil }}
			done := make(chan error, 1)
			go func() {
				done <- r.execute(ctx, "windows", []engine.Step{{Kind: "key", Key: "a", Action: "tap"}})
			}()
			if err := gate.Wait(ctx, replaygate.Request); err != nil {
				t.Fatal(err)
			}
			if len(recorder.Batches()) != 0 {
				t.Fatal("an event was sent before the gate released")
			}
			if err := gate.Notify(signal); err != nil {
				t.Fatal(err)
			}
			err := <-done
			if signal == replaygate.Release {
				if err != nil || len(recorder.Batches()) != 1 {
					t.Fatalf("release got %v and %+v", err, recorder.Batches())
				}
			} else if err == nil || len(recorder.Batches()) != 0 {
				t.Fatalf("abort got %v and %+v", err, recorder.Batches())
			}
		})
	}
}

type limitedClient struct{ *makc.Client }

func (limitedClient) Capabilities(context.Context) (makc.Capabilities, error) {
	return makc.Capabilities{}, nil
}

func neverOpen(t *testing.T) func(context.Context, desktopBackend) (desktopClient, error) {
	t.Helper()
	return func(context.Context, desktopBackend) (desktopClient, error) {
		t.Fatal("opened before validation and confirmation")
		return nil, nil
	}
}
