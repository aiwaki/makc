// Command inspect validates a Playground export and prints its dry-run plan.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
)

const maxScenarioBytes = 64 * 1024

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "inspect: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("inspect", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: inspect <scenario.json|->")
		fmt.Fprintln(stderr, "Validate and print the dry-run plan. '-' reads from stdin.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return errors.New("expected one scenario file")
	}
	input := stdin
	if path := flags.Arg(0); path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
	}
	steps, err := readScenario(input)
	if err != nil {
		return err
	}
	inspection, err := engine.Inspect(steps)
	if err != nil {
		problem := engine.DescribeError(err)
		if problem.Step >= 0 {
			return fmt.Errorf("step %d: %s", problem.Step+1, problem.Message)
		}
		return errors.New(problem.Message)
	}
	_, err = io.WriteString(stdout, formatPlan(steps, inspection))
	return err
}

func readScenario(input io.Reader) ([]engine.Step, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxScenarioBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read scenario: %w", err)
	}
	if len(data) > maxScenarioBytes {
		return nil, errors.New("scenario file exceeds 64 KiB")
	}
	var document struct {
		Version int               `json:"version"`
		Steps   []json.RawMessage `json:"steps"`
		Fault   json.RawMessage   `json:"fault"`
	}
	if err := decode(data, &document); err != nil {
		return nil, fmt.Errorf("invalid scenario: %w", err)
	}
	if document.Version != 1 {
		return nil, errors.New("expected a version 1 scenario")
	}
	if document.Steps == nil {
		return nil, errors.New("expected a steps array")
	}
	if len(document.Steps) > engine.MaxSteps {
		return nil, fmt.Errorf("expected no more than %d steps", engine.MaxSteps)
	}
	steps := make([]engine.Step, len(document.Steps))
	for i, raw := range document.Steps {
		if err := decode(raw, &steps[i]); err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return steps, nil
}

func decode(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON value")
	}
	return nil
}

func formatPlan(steps []engine.Step, inspection engine.Inspection) string {
	var out strings.Builder
	plan := inspection.Plan
	fmt.Fprintf(&out, "Dry run: %d steps, %d input events, %s programmed pauses\n",
		len(plan.Steps), plan.EventCount, plan.PauseDuration)
	for i, step := range plan.Steps {
		fmt.Fprintf(&out, "  %02d  %-6s  events: %d", i+1, steps[i].Kind, step.EventCount)
		if step.PauseDuration > 0 {
			fmt.Fprintf(&out, ", pause %s", step.PauseDuration)
		}
		out.WriteByte('\n')
	}
	requirements := make([]string, len(plan.Requirements))
	for i, requirement := range plan.Requirements {
		requirements[i] = string(requirement)
	}
	if len(requirements) == 0 {
		out.WriteString("Requirements: none\n")
	} else {
		fmt.Fprintf(&out, "Requirements: %s\n", strings.Join(requirements, ", "))
	}
	if len(inspection.Path) > 1 {
		point := inspection.Path[len(inspection.Path)-1]
		fmt.Fprintf(&out, "Pointer preview: (0, 0) -> (%d, %d)\n", point.X, point.Y)
	}
	for _, warning := range plan.Warnings {
		fmt.Fprintf(&out, "Warning at step %d: %s (%s)\n", warning.StepIndex+1, warning.Kind, warning.Control)
	}
	return out.String()
}
