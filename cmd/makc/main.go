// Command makc is an offline scenario inspector, simulator and diagnostic tool.
// None of its subcommands open a desktop input backend.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/scenario"
)

const usage = `Usage:
  makc inspect [-target profile] [-json] <scenario.json|->
  makc simulate [-json] <scenario.json|->
  makc doctor [-json]

Profiles: windows, macos, linux-uinput, linux-uinput-x11, linux-portal,
          linux-portal-monitor, hid, test. No system input is sent.
`

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "makc:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, out, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	verb := args[0]
	switch verb {
	case "-h", "--help", "help":
		_, err := io.WriteString(out, usage)
		return err
	case "doctor", "inspect", "simulate":
	default:
		return errors.New(usage)
	}
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	asJSON := fs.Bool("json", false, "machine-readable output")
	var target string
	if verb == "inspect" {
		fs.StringVar(&target, "target", "", "offline target profile")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if verb == "doctor" {
		if fs.NArg() != 0 {
			return errors.New(usage)
		}
		return doctor(out, *asJSON)
	}
	if fs.NArg() != 1 {
		return errors.New(usage)
	}
	input := stdin
	if path := fs.Arg(0); path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		input = f
	}
	if verb == "simulate" {
		return simulate(input, out, *asJSON)
	}
	return inspect(input, out, *asJSON, makc.Target(target))
}

func simulate(in io.Reader, out io.Writer, asJSON bool) error {
	doc, err := scenario.ReadDocument(in)
	if err != nil {
		return err
	}
	trace, err := scenario.SimulateVirtual(nil, doc.Steps, doc.SimulationFault())
	if err != nil {
		return describe(err)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(trace)
	}
	var buf strings.Builder
	fmt.Fprintf(&buf, "Simulation: %s (%s virtual time)\n", trace.Outcome, trace.Report.VirtualElapsed)
	if trace.FailedStep >= 0 {
		fmt.Fprintf(&buf, "Step %d", trace.FailedStep+1)
		if trace.Report.FailedEvent >= 0 {
			fmt.Fprintf(&buf, ", event %d", trace.Report.FailedEvent+1)
		}
		fmt.Fprintf(&buf, ": %s\n", trace.Error)
	}
	fmt.Fprintf(&buf, "Accepted: %d; recovery releases: %d; remaining holds: %d\n", trace.Accepted, trace.Released, len(trace.Held))
	if trace.ReleaseError != "" {
		fmt.Fprintf(&buf, "Recovery: %s\n", trace.ReleaseError)
	}
	_, err = io.WriteString(out, buf.String())
	return err
}

func describe(err error) error {
	p := scenario.DescribeError(err)
	if p.Step >= 0 {
		return fmt.Errorf("step %d: %s", p.Step+1, p.Message)
	}
	return err
}

type issue struct {
	Step    int    `json:"step"`
	Event   int    `json:"event"`
	Message string `json:"message"`
}

func inspect(in io.Reader, out io.Writer, asJSON bool, target makc.Target) error {
	steps, err := scenario.ReadAnalysisScenario(in)
	if err != nil {
		return err
	}
	var plan scenario.Inspection
	var report makc.PreflightReport
	if target == "" {
		plan, err = scenario.InspectAnalysis(steps)
	} else {
		plan, report, err = scenario.PreflightAnalysis(steps, target)
	}
	if err != nil && len(report.Issues) == 0 {
		return describe(err)
	}
	issues := make([]issue, 0, len(report.Issues))
	for _, v := range report.Issues {
		issues = append(issues, issue{v.StepIndex, v.EventIndex, v.Err.Error()})
	}
	if asJSON {
		result := struct {
			scenario.Inspection
			Target makc.Target `json:"target,omitempty"`
			Issues []issue     `json:"issues"`
		}{plan, target, issues}
		if err := json.NewEncoder(out).Encode(result); err != nil {
			return err
		}
	} else {
		if _, err := io.WriteString(out, formatPlan(steps, plan)); err != nil {
			return err
		}
		if target != "" {
			if _, err := fmt.Fprintf(out, "Target %s: %d incompatibilities\n", target, len(issues)); err != nil {
				return err
			}
		}
		for _, v := range issues {
			if _, err := fmt.Fprintf(out, "Step %d, event %d: %s\n", v.Step+1, v.Event+1, v.Message); err != nil {
				return err
			}
		}
	}
	if len(issues) != 0 {
		return errors.New("incompatible target")
	}
	return nil
}

func formatPlan(steps []scenario.Step, inspection scenario.Inspection) string {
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
