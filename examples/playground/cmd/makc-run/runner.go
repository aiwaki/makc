package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

type desktopBackend struct {
	mouse    makc.MouseInjectionBackend
	keyboard makc.KeyboardInjectionBackend
	absolute bool
}

func backendFor(goos string, plan makc.SequencePlan) (desktopBackend, error) {
	switch goos {
	case "windows":
		return desktopBackend{mouse: makc.MouseInjectionSendInput, keyboard: makc.KeyboardInjectionSendInput}, nil
	case "darwin":
		return desktopBackend{mouse: makc.MouseInjectionCGEvent, keyboard: makc.KeyboardInjectionCGEvent}, nil
	case "linux":
		backend := desktopBackend{mouse: makc.MouseInjectionXDGPortal, keyboard: makc.KeyboardInjectionXDGPortal}
		for _, requirement := range plan.Requirements {
			switch requirement {
			case makc.SequenceUnicodeText:
				return desktopBackend{}, errors.New("the Linux desktop portal does not support text steps; use individual key steps")
			case makc.SequenceAbsoluteMove:
				backend.absolute = true
			}
		}
		return backend, nil
	default:
		return desktopBackend{}, fmt.Errorf("desktop replay is not supported on %s", goos)
	}
}

type desktopClient interface {
	Capabilities(context.Context) (makc.Capabilities, error)
	Run(context.Context, makc.InputSequence) error
	Close() error
}

func openDesktop(ctx context.Context, backend desktopBackend) (desktopClient, error) {
	opts := []makc.Option{makc.WithMouseInjection(backend.mouse), makc.WithKeyboardInjection(backend.keyboard)}
	if backend.absolute {
		opts = append(opts, makc.WithPortalAbsolutePointer())
	}
	return makc.OpenContext(ctx, opts...)
}

type runner struct {
	input    io.Reader
	output   io.Writer
	open     func(context.Context, desktopBackend) (desktopClient, error)
	leadTime time.Duration
	gate     replaygate.Dir
}

func (r runner) execute(ctx context.Context, goos string, steps []engine.Step) (err error) {
	sequence, inspection, err := engine.Compile(steps)
	if err != nil {
		problem := engine.DescribeError(err)
		if problem.Step >= 0 {
			return fmt.Errorf("step %d: %s", problem.Step+1, problem.Message)
		}
		return err
	}
	plan := inspection.Plan
	if plan.EventCount == 0 {
		return errors.New("scenario has no input events")
	}
	if len(plan.Warnings) != 0 {
		w := plan.Warnings[0]
		return fmt.Errorf("step %d: %s (%s); desktop replay requires matched presses and releases",
			w.StepIndex+1, w.Kind, w.Control)
	}
	backend, err := backendFor(goos, plan)
	if err != nil {
		return err
	}
	if err := r.review(steps, plan, backend); err != nil {
		return err
	}
	if r.gate != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() {
			if r.gate.Wait(ctx, replaygate.Abort) == nil {
				cancel()
			}
		}()
	}
	if err := confirm(ctx, r.input); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	client, err := r.open(ctx, backend)
	if err != nil {
		return fmt.Errorf("open %s desktop backend: %w", backend.mouse, err)
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	caps, err := client.Capabilities(ctx)
	if err != nil {
		return err
	}
	if err := checkCapabilities(plan, caps); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(r.output, "Starting in %s. Focus the intended app; Ctrl+C in this terminal cancels.\n", r.leadTime); err != nil {
		return err
	}
	timer := time.NewTimer(r.leadTime)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if r.gate != "" {
		if err := r.gate.Notify(replaygate.Request); err != nil {
			return fmt.Errorf("request replay start: %w", err)
		}
		wait, cancel := context.WithTimeout(ctx, replaygate.Timeout)
		err := r.gate.Wait(wait, replaygate.Release)
		cancel()
		if err != nil {
			return fmt.Errorf("wait for observer: %w", err)
		}
	}
	if err := client.Run(ctx, sequence); err != nil {
		var failure *makc.SequenceExecutionError
		if errors.As(err, &failure) {
			return runFailure{failure}
		}
		return err
	}
	_, err = fmt.Fprintln(r.output, "Backend reported completion.")
	return err
}

type runFailure struct{ failure *makc.SequenceExecutionError }

func (e runFailure) Error() string {
	message := fmt.Sprintf("step %d: %v", e.failure.StepIndex+1, e.failure.Err)
	if e.failure.ReleaseErr != nil {
		message += fmt.Sprintf("\nRelease error: %v", e.failure.ReleaseErr)
	}
	return message
}

func (e runFailure) Unwrap() error { return e.failure }

func (r runner) review(steps []engine.Step, plan makc.SequencePlan, backend desktopBackend) error {
	var out strings.Builder
	fmt.Fprintf(&out, "Desktop replay on %s: %d steps, %d events, %s in programmed pauses\n",
		backend.mouse, len(steps), plan.EventCount, plan.PauseDuration)
	for i, step := range steps {
		fmt.Fprintf(&out, "%2d  ", i+1)
		switch step.Kind {
		case "move":
			mode := "to"
			if step.Relative {
				mode = "by"
			}
			fmt.Fprintf(&out, "Move %s (%d, %d)\n", mode, *step.X, *step.Y)
		case "key":
			fmt.Fprintf(&out, "Key %+q: %s\n", step.Key, step.Action)
		case "mouse":
			fmt.Fprintf(&out, "Button %+q: %s\n", step.Button, step.Action)
		case "scroll":
			fmt.Fprintf(&out, "Scroll %s: %d\n", step.Axis, *step.Delta)
		case "text":
			fmt.Fprintf(&out, "Text: %+q\n", step.Text)
		case "pause":
			fmt.Fprintf(&out, "Pause: %d ms\n", *step.DelayMS)
		}
	}
	if backend.absolute {
		out.WriteString("The Linux portal will ask you to select a monitor. Absolute coordinates are local to it.\n")
	}
	out.WriteString("Input goes to the local desktop, not to the Playground. Only run it in a session you control.\n")
	out.WriteString("Type RUN and press Enter to confirm: ")
	_, err := io.WriteString(r.output, out.String())
	return err
}

func confirm(ctx context.Context, input io.Reader) error {
	// Terminal reads block; returning on cancellation lets the CLI exit immediately.
	answer := make(chan string, 1)
	go func() {
		line, err := bufio.NewReader(io.LimitReader(input, 64)).ReadString('\n')
		if err != nil {
			line = ""
		}
		answer <- line
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case line := <-answer:
		if line != "RUN\n" && line != "RUN\r\n" {
			return errors.New("not confirmed; no input sent")
		}
		return nil
	}
}

func checkCapabilities(plan makc.SequencePlan, caps makc.Capabilities) error {
	for _, requirement := range plan.Requirements {
		var supported bool
		switch requirement {
		case makc.SequenceAbsoluteMove:
			supported = caps.AbsoluteMove
		case makc.SequenceRelativeMove:
			supported = caps.RelativeMove
		case makc.SequenceMouseButtons, makc.SequenceVerticalWheel, makc.SequenceHorizontalWheel:
			supported = caps.MouseButtons
		case makc.SequenceKeys, makc.SequenceScanCodes:
			supported = caps.KeyInput
		case makc.SequenceUnicodeText:
			supported = caps.UnicodeText
		}
		if !supported {
			return fmt.Errorf("backend did not provide %s; no input sent", requirement)
		}
	}
	return nil
}
