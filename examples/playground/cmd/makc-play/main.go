// Command makc-play starts a desktop replay with optional independent observation.
package main

import (
	"bufio"
	"context"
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
)

const (
	usage            = "Usage: makc-play [-observe [-model model.json]] <scenario.json>"
	startupTimeout   = 8 * time.Second
	observerIdle     = 300 * time.Millisecond
	finalObservation = observerIdle + 100*time.Millisecond
)

type options struct {
	scenario string
	observe  bool
	model    string
}

func parse(args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet("makc-play", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&opts.observe, "observe", false, "watch for cursor gestures without modifying desktop input")
	flags.StringVar(&opts.model, "model", "", "model file instead of the scenario's own route template")
	if err := flags.Parse(args); err != nil {
		return options{}, err
	}
	if flags.NArg() != 1 || flags.Arg(0) == "-" {
		return options{}, errors.New(usage)
	}
	if opts.model != "" && !opts.observe {
		return options{}, errors.New("model requires -observe")
	}
	opts.scenario = flags.Arg(0)
	return opts, nil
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
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		os.Exit(exit.ExitCode())
	}
	if errors.Is(err, context.Canceled) {
		os.Exit(130)
	}
	os.Exit(1)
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
	replay := exec.Command(filepath.Join(dir, "makc-run"+suffix), opts.scenario)
	replay.Stdin, replay.Stdout, replay.Stderr = os.Stdin, os.Stdout, os.Stderr
	if !opts.observe {
		return replay.Run()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	observeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"-live", "-announce-ready", "-idle", observerIdle.String()}
	if opts.model == "" {
		args = append(args, "route="+opts.scenario)
	} else {
		args = append(args, "-model", opts.model)
	}
	observer := exec.CommandContext(observeCtx, filepath.Join(dir, "pattern-check"+suffix), args...)
	observer.Stderr = os.Stderr
	return launch(ctx, cancel, observer, replay.Run, os.Stdout, startupTimeout, finalObservation)
}

func launch(ctx context.Context, stopObserver context.CancelFunc, observer *exec.Cmd, replay func() error, output io.Writer, startup, settle time.Duration) error {
	defer stopObserver()
	stream, err := observer.StdoutPipe()
	if err != nil {
		return err
	}
	if err := observer.Start(); err != nil {
		stream.Close()
		return fmt.Errorf("start observer: %w", err)
	}
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		readySent := false
		reader := bufio.NewScanner(stream)
		for reader.Scan() {
			if reader.Text() == patterns.ReadyLine {
				if !readySent {
					close(ready)
					readySent = true
				}
				continue
			}
			if _, err := fmt.Fprintln(output, reader.Text()); err != nil {
				stopObserver()
				done <- errors.Join(err, stream.Close(), observer.Wait())
				return
			}
		}
		if reader.Err() != nil {
			stopObserver()
		}
		done <- errors.Join(reader.Err(), observer.Wait())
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
	if err := replay(); err != nil {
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
		return nil
	}
}

func observerExited(stage string, err error) error {
	if err == nil {
		return fmt.Errorf("observer exited %s", stage)
	}
	return fmt.Errorf("observer exited %s: %w", stage, err)
}
