package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/aiwaki/makc"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, makc.OpenContext); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, out io.Writer, open func(context.Context, ...makc.Option) (*makc.Client, error)) (err error) {
	var click, dryRun bool
	var text string
	var seed int64

	flags := flag.NewFlagSet("sequence", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.BoolVar(&click, "click", false, "include a left-click step")
	flags.BoolVar(&dryRun, "dry-run", false, "summarize the sequence without opening a backend")
	flags.StringVar(&text, "text", "", "optional text to type")
	flags.Int64Var(&seed, "seed", 42, "input profile seed")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("sequence does not accept positional arguments")
	}

	profile := makc.BalancedInputProfile(seed)
	sequence := makc.NewInputSequence(
		makc.MoveStep(makc.Rel(12, 0)),
		makc.PauseStep(80*time.Millisecond),
		makc.MoveStep(makc.Rel(-12, 0)),
	)

	if click {
		sequence = sequence.Append(makc.ClickStep(makc.ButtonLeft, profile.Click))
	}
	if text != "" {
		sequence = sequence.Append(makc.TextStep(text, profile.Typing))
	}
	if dryRun {
		plan, err := sequence.DryRun()
		if err != nil {
			return err
		}
		return writePlan(out, plan)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := open(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()

	log.Printf("mouse injection backend: %s", client.Mouse.InjectionBackend())
	log.Printf("keyboard injection backend: %s", client.Keyboard.InjectionBackend())
	log.Printf("sequence steps: %d", len(sequence.Steps))

	return client.Run(ctx, sequence)
}

func writePlan(out io.Writer, plan makc.SequencePlan) error {
	var report strings.Builder
	fmt.Fprintf(&report, "dry run: %d steps, %d input events, %s of programmed pauses\n", len(plan.Steps), plan.EventCount, plan.PauseDuration)
	for i, step := range plan.Steps {
		fmt.Fprintf(&report, "step %d: %s, %d input events, %s pause\n", i, step.Kind, step.EventCount, step.PauseDuration)
	}
	if len(plan.Requirements) != 0 {
		fmt.Fprintln(&report, "required backend operations:", plan.Requirements)
	}
	for _, warning := range plan.Warnings {
		fmt.Fprintf(&report, "warning at step %d, event %d: %s (%s)\n", warning.StepIndex, warning.EventIndex, warning.Kind, warning.Control)
	}
	_, err := io.WriteString(out, report.String())
	return err
}
