package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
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
	if _, err := parse([]string{"-expect", "route", "my route.json"}); err == nil {
		t.Fatal("enabled an expectation without observation")
	}
	if _, err := parse([]string{"-observe", "-expect", "check", "my route.json"}); err == nil {
		t.Fatal("accepted a model gesture with a route template")
	}
}

func TestObserverArgumentsKeepRouteChecksSeparate(t *testing.T) {
	assert := &assertion{"route", replaygate.Dir("test gate")}
	const scenario = "my route.json"
	for _, tt := range []struct {
		opts options
		gate *assertion
		want []string
	}{
		{options{scenario: scenario}, nil, []string{"route=" + scenario}},
		{options{scenario: scenario}, assert, []string{"-gate", "test gate", "-route-check", scenario}},
		{options{scenario: scenario, model: "model.json"}, assert, []string{"-gate", "test gate", "-model", "model.json"}},
	} {
		got := observerArgs(tt.opts, tt.gate)
		want := append([]string{"-live", "-announce-ready", "-idle", observerIdle.String()}, tt.want...)
		if !slices.Equal(got, want) {
			t.Errorf("observer arguments: got %q, want %q", got, want)
		}
	}
}

func TestRouteToleranceFlagsReachTheObserver(t *testing.T) {
	const scenario = "my route.json"
	opts, err := parse([]string{"-observe", "-expect", "route",
		"-route-radius", "5.5", "-route-early", "0", "-route-late", "700ms", scenario})
	if err != nil {
		t.Fatal(err)
	}
	gate := &assertion{"route", replaygate.Dir("test gate")}
	want := []string{"-live", "-announce-ready", "-idle", "300ms", "-gate", "test gate", "-route-check", scenario,
		"-route-early", "0s", "-route-late", "700ms", "-route-radius", "5.5"}
	if got := observerArgs(opts, gate); !slices.Equal(got, want) {
		t.Fatalf("observer arguments: got %q, want %q", got, want)
	}
	if got := opts.observationSettle(); got != 800*time.Millisecond {
		t.Fatalf("observer would settle after %s, want 800ms", got)
	}

	defaults, err := parse([]string{"-observe", "-expect", "route", scenario})
	if err != nil {
		t.Fatal(err)
	}
	if got := defaults.observationSettle(); got != finalObservation {
		t.Fatalf("default settle changed to %s", got)
	}
}

func TestRouteToleranceFlagsRejectInvalidSettings(t *testing.T) {
	for _, args := range [][]string{
		{"-route-radius", "3"},
		{"-observe", "-route-late", "700ms"},
		{"-observe", "-expect", "route", "-model", "model.json", "-route-early", "0"},
		{"-observe", "-expect", "route", "-route-radius", "NaN"},
		{"-observe", "-expect", "route", "-route-radius", "51"},
		{"-observe", "-expect", "route", "-route-early", "-1ms"},
		{"-observe", "-expect", "route", "-route-late", "3s"},
	} {
		if _, err := parse(append(args, "scenario.json")); err == nil {
			t.Errorf("accepted incompatible or invalid arguments: %q", args)
		}
	}
}

func TestExpectationCountsOnlyAfterArming(t *testing.T) {
	for _, tt := range []struct {
		mode string
		hit  bool
	}{
		{"gated-hit", true},
		{"gated-early", false},
	} {
		t.Run(tt.mode, func(t *testing.T) {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			gate := replaygate.Dir(t.TempDir())
			observer := observerCommand(ctx, tt.mode)
			observer.Env = append(observer.Env, "MAKC_TEST_GATE="+string(gate))
			var out bytes.Buffer
			err := launch(ctx, stop, observer, func() error {
				if err := gate.Notify(replaygate.Request); err != nil {
					return err
				}
				return gate.Wait(ctx, replaygate.Release)
			}, &out, time.Second, 100*time.Millisecond, &assertion{"route", gate})
			if (tt.hit && err != nil) || (!tt.hit && !errors.Is(err, errNoMatch)) {
				t.Fatalf("unexpected assertion result: %v; output=%q", err, out.String())
			}
			if (tt.hit && exitCode(err) != 0) || (!tt.hit && exitCode(err) != 3) {
				t.Fatalf("unexpected assertion exit code %d", exitCode(err))
			}
			if strings.Contains(out.String(), "early") || (tt.hit != strings.Contains(out.String(), "after")) {
				t.Fatalf("unexpected observation output: %q", out.String())
			}
		})
	}
}

func TestExpectationAbortsAnUnreleasedReplayIfObserverExits(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	gate := replaygate.Dir(t.TempDir())
	observer := observerCommand(ctx, "gated-exit")
	prompt, closePrompt := io.Pipe()
	defer prompt.Close()
	defer closePrompt.Close()
	observer.Stdin = prompt
	err := launch(ctx, stop, observer, func() error {
		closePrompt.Close()
		return gate.Wait(ctx, replaygate.Abort)
	}, io.Discard, time.Second, time.Millisecond, &assertion{"route", gate})
	if err == nil || !strings.Contains(err.Error(), "before replay was released") {
		t.Fatalf("unexpected result after losing observer: %v", err)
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
	}, &output, 5*time.Second, 100*time.Millisecond, nil)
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
			}, io.Discard, tt.timeout, 0, nil)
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
	}, io.Discard, 5*time.Second, time.Hour, nil)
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
	case "gated-hit", "gated-early":
		fmt.Fprintln(os.Stdout, patterns.ReadyLine)
		fmt.Fprintln(os.Stdout, `{"pattern":"route","early":true}`)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := replaygate.Dir(os.Getenv("MAKC_TEST_GATE")).Wait(ctx, replaygate.Arm); err != nil {
			os.Exit(4)
		}
		fmt.Fprintln(os.Stdout, patterns.ArmedLine)
		if os.Getenv("MAKC_TEST_OBSERVER") == "gated-hit" {
			fmt.Fprintln(os.Stdout, `{"pattern":"route","after":true}`)
		}
	case "gated-exit":
		fmt.Fprintln(os.Stdout, patterns.ReadyLine)
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(3)
	default:
		return
	}
	time.Sleep(10 * time.Second)
	os.Exit(0)
}
