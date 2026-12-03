package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
)

func TestParseObservationIsOptIn(t *testing.T) {
	bare, err := parse([]string{"my route.json"})
	if err != nil || bare.observe || bare.scenario != "my route.json" {
		t.Fatalf("unexpected options %+v, %v", bare, err)
	}
	watch, err := parse([]string{"-observe", "-model", "model.json", "my route.json"})
	if err != nil || !watch.observe || watch.model != "model.json" {
		t.Fatalf("unexpected options %+v, %v", watch, err)
	}
	if _, err := parse([]string{"-model", "model.json", "my route.json"}); err == nil {
		t.Fatal("enabled a model without explicitly opting in")
	}
}

func TestLaunchWaitsForObserverAndOnlyForwardsMatches(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	observer := observerCommand(ctx, "ready")
	var output bytes.Buffer
	calls := 0
	err := launch(context.Background(), stop, observer, func() error {
		calls++
		return nil
	}, &output, 5*time.Second, 100*time.Millisecond)
	if err != nil || calls != 1 || strings.TrimSpace(output.String()) != `{"pattern":"route"}` {
		t.Fatalf("got %v, %d replay calls and output %q", err, calls, output.String())
	}
	if observer.ProcessState == nil {
		t.Fatal("observer was not reaped")
	}
}

func TestLaunchDoesNotReplayWhenObserverCannotStart(t *testing.T) {
	for _, tt := range []struct {
		mode, want string
		timeout    time.Duration
	}{
		{"exit", "before it was ready", 5 * time.Second},
		{"silent", "replay not started", 50 * time.Millisecond},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			err := launch(context.Background(), stop, observerCommand(ctx, tt.mode), func() error {
				t.Error("replay started without readiness")
				return nil
			}, io.Discard, tt.timeout, 0)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLaunchReturnsReplayErrorAndStopsObserver(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	observer := observerCommand(ctx, "ready")
	rejected := errors.New("confirmation declined")
	err := launch(context.Background(), stop, observer, func() error {
		return rejected
	}, io.Discard, 5*time.Second, time.Hour)
	if !errors.Is(err, rejected) || observer.ProcessState == nil {
		t.Fatalf("got %v, observer state=%v", err, observer.ProcessState)
	}
}

func observerCommand(ctx context.Context, mode string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestObserverChild$")
	cmd.Env = append(os.Environ(), "MAKC_TEST_OBSERVER="+mode)
	return cmd
}

func TestObserverChild(t *testing.T) {
	switch os.Getenv("MAKC_TEST_OBSERVER") {
	case "ready":
		fmt.Fprintln(os.Stdout, patterns.ReadyLine)
		fmt.Fprintln(os.Stdout, `{"pattern":"route"}`)
	case "exit":
		os.Exit(3)
	case "silent":
	default:
		return
	}
	time.Sleep(10 * time.Second)
	os.Exit(0)
}
