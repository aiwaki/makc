// Command makc-play starts a desktop replay with optional independent observation.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
	"github.com/aiwaki/makc/examples/playground/internal/routeopts"
)

const (
	usage            = "Usage: makc-play [-observe [-model model.json] [-expect name]] <scenario.json>\n       makc-play -observe -expect route [-route-radius px] [-route-early duration] [-route-late duration] <scenario.json>"
	startupTimeout   = 8 * time.Second
	observerIdle     = 300 * time.Millisecond
	observerDrain    = 100 * time.Millisecond
	finalObservation = observerIdle + observerDrain
)

var errNoMatch = errors.New("expected pattern was not observed")

type options struct {
	scenario  string
	observe   bool
	model     string
	expect    string
	route     routeopts.Options
	routeArgs []string
}

type assertion struct {
	name string
	gate replaygate.Dir
}

func parse(args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet("makc-play", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&opts.observe, "observe", false, "watch for cursor gestures without modifying desktop input")
	flags.StringVar(&opts.model, "model", "", "model file instead of the scenario's own route template")
	flags.StringVar(&opts.expect, "expect", "", "fail if this pattern is not observed during replay")
	opts.route.Bind(flags)
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 1 || flags.Arg(0) == "-" {
		return options{}, errors.New(usage)
	}
	if opts.model != "" && !opts.observe {
		return options{}, errors.New("model requires -observe")
	}
	if opts.expect != "" && !opts.observe {
		return options{}, errors.New("expect requires -observe")
	}
	if opts.expect != "" && opts.model == "" && opts.expect != "route" {
		return options{}, errors.New("the route template reports only the pattern named route")
	}
	opts.routeArgs = routeopts.ExplicitArgs(flags)
	if len(opts.routeArgs) != 0 && !opts.fixedRoute() {
		return options{}, errors.New("route tolerance flags require -observe -expect route without -model")
	}
	if err := opts.route.Validate(); err != nil {
		return options{}, err
	}
	opts.scenario = flags.Arg(0)
	return opts, nil
}

func (o options) fixedRoute() bool {
	return o.expect == "route" && o.model == ""
}

func (o options) observationSettle() time.Duration {
	if o.fixedRoute() {
		return max(finalObservation, o.route.Late+observerDrain)
	}
	return finalObservation
}

func main() {
	opts, err := parse(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Println(usage)
		return
	}
	if err == nil {
		err = run(opts)
	}
	if err == nil {
		return
	}
	fmt.Fprintf(os.Stderr, "makc-play: %v\n", err)
	os.Exit(exitCode(err))
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return exit.ExitCode()
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	if errors.Is(err, errNoMatch) {
		return 3
	}
	return 1
}

func run(opts options) error {
	if opts.observe && runtime.GOOS != "windows" {
		return errors.New("live observation is available on Windows")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(executable)
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	// Do not kill the sender when observing is interrupted: its own Ctrl+C
	// handler needs time to release any held controls.
	var verify *assertion
	var replayArgs []string
	if opts.expect != "" {
		gate, err := os.MkdirTemp("", "makc-play-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(gate)
		verify = &assertion{opts.expect, replaygate.Dir(gate)}
		replayArgs = append(replayArgs, "-gate", gate)
	}
	replay := exec.Command(filepath.Join(dir, "makc-run"+suffix), append(replayArgs, opts.scenario)...)
	replay.Stdin, replay.Stdout, replay.Stderr = os.Stdin, os.Stdout, os.Stderr
	if !opts.observe {
		return replay.Run()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	observeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	observer := exec.CommandContext(observeCtx, filepath.Join(dir, "pattern-check"+suffix), observerArgs(opts, verify)...)
	observer.Stderr = os.Stderr
	return launch(ctx, cancel, observer, replay.Run, os.Stdout, startupTimeout, opts.observationSettle(), verify)
}

func observerArgs(opts options, verify *assertion) []string {
	args := []string{"-live", "-announce-ready", "-idle", observerIdle.String()}
	if verify != nil {
		args = append(args, "-gate", string(verify.gate))
	}
	switch {
	case opts.model != "":
		return append(args, "-model", opts.model)
	case verify != nil:
		args = append(args, "-route-check", opts.scenario)
		return append(args, opts.routeArgs...)
	default:
		return append(args, "route="+opts.scenario)
	}
}

func launch(ctx context.Context, stopObserver context.CancelFunc, observer *exec.Cmd, replay func() error, output io.Writer, startup, settle time.Duration, verify *assertion) error {
	defer stopObserver()
	stream, err := observer.StdoutPipe()
	if err != nil {
		return err
	}
	if err := observer.Start(); err != nil {
		stream.Close()
		return fmt.Errorf("start observer: %w", err)
	}
	ready, armed, matched, exited := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	observerDone := done
	go func() {
		defer close(exited)
		var readySent, isArmed, matchSeen bool
		reader := bufio.NewScanner(stream)
		for reader.Scan() {
			switch reader.Text() {
			case patterns.ReadyLine:
				if !readySent {
					close(ready)
					readySent = true
				}
				continue
			case patterns.ArmedLine:
				if !isArmed {
					close(armed)
					isArmed = true
				}
				continue
			}
			if verify != nil {
				if !isArmed {
					continue
				}
				var match patterns.Match
				if !matchSeen && json.Unmarshal(reader.Bytes(), &match) == nil && match.Pattern == verify.name {
					close(matched)
					matchSeen = true
				}
			}
			if _, err := fmt.Fprintln(output, reader.Text()); err != nil {
				stopObserver()
				observerDone <- errors.Join(err, stream.Close(), observer.Wait())
				return
			}
		}
		if reader.Err() != nil {
			stopObserver()
		}
		observerDone <- errors.Join(reader.Err(), observer.Wait())
	}()
	defer func() {
		stopObserver()
		if done != nil {
			<-done
		}
	}()
	start := time.NewTimer(startup)
	defer start.Stop()
	select {
	case <-ready:
	case err := <-done:
		done = nil
		return observerExited("before it was ready", err)
	case <-ctx.Done():
		return ctx.Err()
	case <-start.C:
		return errors.New("observer was not ready before the startup deadline; replay not started")
	}
	select {
	case err := <-done:
		done = nil
		return observerExited("before replay", err)
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if verify != nil {
		err = runGated(ctx, replay, verify.gate, armed, exited)
	} else {
		err = replay()
	}
	if err != nil {
		return fmt.Errorf("replay: %w", err)
	}
	end := time.NewTimer(settle)
	defer end.Stop()
	select {
	case err := <-done:
		done = nil
		if ctx.Err() == nil {
			return observerExited("before observation completed (replay already ended)", err)
		}
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	case <-end.C:
		if verify != nil {
			select {
			case <-matched:
			default:
				return fmt.Errorf("%w: %q", errNoMatch, verify.name)
			}
		}
		return nil
	}
}

func runGated(ctx context.Context, replay func() error, gate replaygate.Dir, armed, exited <-chan struct{}) error {
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	replayDone, request := make(chan error, 1), make(chan error, 1)
	go func() { replayDone <- replay() }()
	go func() { request <- gate.Wait(wait, replaygate.Request) }()
	abort := func(reason error) error {
		// The runner is still before its first input event. Let it exit on its
		// normal error path instead of killing a possibly interactive process.
		return errors.Join(reason, gate.Notify(replaygate.Abort), <-replayDone)
	}
	select {
	case err := <-replayDone:
		return err
	case err := <-request:
		if err != nil {
			return abort(err)
		}
	case <-ctx.Done():
		return abort(ctx.Err())
	case <-exited:
		return abort(errors.New("observer exited before replay was released"))
	}
	if err := gate.Notify(replaygate.Arm); err != nil {
		return abort(err)
	}
	timer := time.NewTimer(replaygate.Timeout)
	defer timer.Stop()
	select {
	case <-armed:
		if err := ctx.Err(); err != nil {
			return abort(err)
		}
		select {
		case <-exited:
			return abort(errors.New("observer exited before replay was released"))
		default:
		}
		if err := gate.Notify(replaygate.Release); err != nil {
			return abort(err)
		}
		return <-replayDone
	case err := <-replayDone:
		return err
	case <-ctx.Done():
		return abort(ctx.Err())
	case <-exited:
		return abort(errors.New("observer exited before replay was released"))
	case <-timer.C:
		return abort(errors.New("observer did not arm; no input released"))
	}
}

func observerExited(stage string, err error) error {
	if err == nil {
		return fmt.Errorf("observer exited %s", stage)
	}
	return fmt.Errorf("observer exited %s: %w", stage, err)
}
