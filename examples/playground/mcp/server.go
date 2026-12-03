package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	pageSize       = 50
	warningLimit   = 16
	diagnosticSize = 512
)

type arguments struct {
	Scenario   json.RawMessage `json:"scenario"`
	StepOffset json.RawMessage `json:"step_offset"`
}

type diagnostic struct {
	Message   string `json:"message"`
	StepIndex *int   `json:"step_index,omitempty"`
}

type result[T any] struct {
	OK    bool        `json:"ok"`
	Data  *T          `json:"data,omitempty"`
	Error *diagnostic `json:"error,omitempty"`
}

type warning struct {
	Kind       makc.SequenceWarningKind `json:"kind"`
	StepIndex  int                      `json:"step_index"`
	EventIndex int                      `json:"event_index"`
	Control    string                   `json:"control"`
}

type validation struct {
	StepCount    int       `json:"step_count"`
	WarningCount int       `json:"warning_count"`
	Warnings     []warning `json:"warnings" jsonschema:"First 16 warnings in plan order."`
}

type plannedStep struct {
	StepIndex  int    `json:"step_index"`
	Kind       string `json:"kind"`
	EventCount int    `json:"event_count"`
	PauseMS    int64  `json:"pause_ms"`
}

type dryRun struct {
	validation
	EventCount   int                        `json:"event_count"`
	PauseMS      int64                      `json:"pause_ms"`
	Requirements []makc.SequenceRequirement `json:"requirements"`
	Steps        *[]plannedStep             `json:"steps,omitempty"`
	NextOffset   *int                       `json:"next_offset,omitempty"`
}

type attempt struct {
	StepIndex *int   `json:"step_index,omitempty"`
	Recovery  bool   `json:"recovery"`
	Attempted int    `json:"attempted"`
	Accepted  int    `json:"accepted"`
	Error     string `json:"error,omitempty"`
}

type simulation struct {
	Outcome      string    `json:"outcome"`
	FailedStep   *int      `json:"failed_step,omitempty"`
	Error        string    `json:"error,omitempty"`
	ReleaseError string    `json:"release_error,omitempty"`
	Accepted     int       `json:"accepted"`
	Released     int       `json:"released"`
	Held         []string  `json:"held"`
	Attempts     []attempt `json:"attempts"`
}

func newServer(logger *slog.Logger) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "makc-mcp", Version: version}, &mcp.ServerOptions{Logger: logger})
	addTool(s, "makc_validate", "Check a JSON v1 scenario (up to 1 MiB and 1024 steps) and return warnings without using the desktop.", false, false, validate)
	addTool(s, "makc_dry_run", "Summarize logical events, pauses, and backend requirements for up to 1024 steps. Supply step_offset to include a page of at most 50 steps.", true, false, plan)
	addTool(s, "makc_simulate", "Run on an in-memory backend (up to 64 KiB, 64 steps, and 15 seconds of pauses) with optional partial-send or cancellation faults. No real input is sent.", false, true, simulate)
	return s
}

func addTool[T any](s *mcp.Server, name, description string, paged, replay bool, run func(context.Context, arguments, int) (T, string, error)) {
	stepLimit := engine.MaxAnalysisSteps
	if replay {
		stepLimit = engine.MaxSteps
	}
	fault := &jsonschema.Schema{Description: "Optional Playground fault metadata."}
	if replay {
		fields := schemaFor[engine.Fault]()
		fields.Required = nil
		fields.Properties["mode"].Enum = []any{"none", "partial", "cancel"}
		fields.Properties["step"].Description = "Zero-based index of an input-producing step."
		fields.Properties["accepted"].Description = "Logical events accepted from the affected batch before the fault."
		fault.AnyOf = []*jsonschema.Schema{fields, {Type: "null"}}
	} else {
		fault.Description += " Ignored by this tool."
	}
	step := schemaFor[engine.Step]()
	step.Properties["kind"].Enum = []any{"move", "pause", "mouse", "key", "text", "scroll"}
	step.Properties["action"].Description = "For mouse: click, down, up. For key: tap, down, up."
	step.Properties["delayMs"].Description = "For pause: a duration from 0 to 5000 milliseconds."
	step.Properties["axis"].Description = "For scroll: vertical or horizontal."
	scenario := objectSchema(map[string]*jsonschema.Schema{
		"version": {Type: "integer", Const: ptr[any](1)},
		"steps":   {Type: "array", Items: step, MaxItems: &stepLimit},
		"fault":   fault,
	}, "version", "steps")
	in := objectSchema(map[string]*jsonschema.Schema{"scenario": scenario}, "scenario")
	if paged {
		in.Properties["step_offset"] = &jsonschema.Schema{Type: "integer", Minimum: ptr(0.0), Description: "Zero-based first step to include. Omit for a summary only."}
	}
	out := schemaFor[result[T]]()
	out.OneOf = []*jsonschema.Schema{
		{Properties: map[string]*jsonschema.Schema{"ok": {Const: ptr[any](true)}}, Required: []string{"data"}, Not: &jsonschema.Schema{Required: []string{"error"}}},
		{Properties: map[string]*jsonschema.Schema{"ok": {Const: ptr[any](false)}}, Required: []string{"error"}, Not: &jsonschema.Schema{Required: []string{"data"}}},
	}
	s.AddTool(&mcp.Tool{
		Name: name, Description: description, InputSchema: in, OutputSchema: out,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, offset, err := decodeArguments(req.Params.Arguments, paged)
		var data T
		var summary string
		if err == nil {
			data, summary, err = run(ctx, args, offset)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			problem := engine.DescribeError(err)
			d := &diagnostic{Message: brief(problem.Message), StepIndex: index(problem.Step)}
			summary := d.Message
			if d.StepIndex != nil {
				summary = fmt.Sprintf("Step index %d: %s", *d.StepIndex, summary)
			}
			return toolResult(result[T]{Error: d}, summary), nil
		}
		return toolResult(result[T]{OK: true, Data: &data}, summary), nil
	})
}

func objectSchema(properties map[string]*jsonschema.Schema, required ...string) *jsonschema.Schema {
	return &jsonschema.Schema{
		Type: "object", Properties: properties, Required: required,
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
	}
}

func schemaFor[T any]() *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	return schema
}

func toolResult[T any](value result[T], summary string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		StructuredContent: value,
		IsError:           !value.OK,
		Content:           []mcp.Content{&mcp.TextContent{Text: summary}},
	}
}

func decodeArguments(raw json.RawMessage, paged bool) (arguments, int, error) {
	var args arguments
	if len(raw) != 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return args, -1, fmt.Errorf("invalid tool arguments: %w", err)
		}
	}
	if len(args.Scenario) == 0 || args.Scenario[0] != '{' {
		return args, -1, errors.New("expected a scenario object")
	}
	if len(args.StepOffset) == 0 {
		return args, -1, nil
	}
	if !paged {
		return args, -1, errors.New("step_offset is only supported by makc_dry_run")
	}
	offset, err := strconv.Atoi(string(args.StepOffset))
	if err != nil || offset < 0 {
		return args, -1, errors.New("step_offset must be a nonnegative integer")
	}
	return args, offset, nil
}

func inspect(raw json.RawMessage) ([]engine.Step, makc.SequencePlan, error) {
	steps, err := engine.ReadAnalysisScenario(bytes.NewReader(raw))
	if err != nil {
		return nil, makc.SequencePlan{}, err
	}
	inspection, err := engine.InspectAnalysis(steps)
	return steps, inspection.Plan, err
}

func validationOf(plan makc.SequencePlan) validation {
	out := validation{StepCount: len(plan.Steps), WarningCount: len(plan.Warnings), Warnings: []warning{}}
	for _, w := range plan.Warnings[:min(len(plan.Warnings), warningLimit)] {
		out.Warnings = append(out.Warnings, warning{w.Kind, w.StepIndex, w.EventIndex, w.Control})
	}
	return out
}

func validate(_ context.Context, args arguments, _ int) (validation, string, error) {
	_, p, err := inspect(args.Scenario)
	if err != nil {
		return validation{}, "", err
	}
	v := validationOf(p)
	return v, fmt.Sprintf("Valid scenario: %d steps, %d warnings.", v.StepCount, v.WarningCount), nil
}

func plan(_ context.Context, args arguments, offset int) (dryRun, string, error) {
	steps, p, err := inspect(args.Scenario)
	if err != nil {
		return dryRun{}, "", err
	}
	out := dryRun{
		validation: validationOf(p), EventCount: p.EventCount, PauseMS: p.PauseDuration.Milliseconds(),
		Requirements: append([]makc.SequenceRequirement{}, p.Requirements...),
	}
	if offset >= 0 {
		offset = min(offset, len(steps))
		end := min(offset+pageSize, len(steps))
		page := make([]plannedStep, 0, end-offset)
		for i := offset; i < end; i++ {
			step := p.Steps[i]
			page = append(page, plannedStep{i, steps[i].Kind, step.EventCount, step.PauseDuration.Milliseconds()})
		}
		out.Steps = &page
		if end < len(steps) {
			out.NextOffset = &end
		}
	}
	return out, fmt.Sprintf("Dry run: %d steps, %d logical events, %d ms of pauses, %d warnings.", out.StepCount, out.EventCount, out.PauseMS, out.WarningCount), nil
}

func simulate(ctx context.Context, args arguments, _ int) (simulation, string, error) {
	doc, err := engine.ReadDocument(bytes.NewReader(args.Scenario))
	if err != nil {
		return simulation{}, "", err
	}
	var fault engine.Fault
	if len(doc.Fault) != 0 {
		dec := json.NewDecoder(bytes.NewReader(doc.Fault))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fault); err != nil {
			return simulation{}, "", fmt.Errorf("invalid simulation fault: %w", err)
		}
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	trace, err := engine.Simulate(ctx, doc.Steps, fault)
	if ctx.Err() != nil {
		return simulation{}, "", ctx.Err()
	}
	if err != nil {
		return simulation{}, "", err
	}
	out := simulationOf(trace)
	summary := fmt.Sprintf("Simulation %s: %d events accepted, %d recovery releases, %d held controls.", out.Outcome, out.Accepted, out.Released, len(out.Held))
	if out.FailedStep != nil {
		summary += fmt.Sprintf(" Failed at step index %d.", *out.FailedStep)
	}
	if out.ReleaseError != "" {
		summary += " Recovery release failed."
	}
	return out, summary, nil
}

func simulationOf(trace engine.Trace) simulation {
	out := simulation{
		Outcome: trace.Outcome, FailedStep: index(trace.FailedStep), Error: brief(trace.Error),
		ReleaseError: brief(trace.ReleaseError), Accepted: trace.Accepted, Released: trace.Released,
		Held: append([]string{}, trace.Held...), Attempts: make([]attempt, 0, len(trace.Attempts)),
	}
	for _, a := range trace.Attempts {
		out.Attempts = append(out.Attempts, attempt{index(a.Step), a.Recovery, len(a.Events), a.Accepted, brief(a.Error)})
	}
	return out
}

func ptr[T any](value T) *T { return &value }

func index(value int) *int {
	if value < 0 {
		return nil
	}
	return &value
}

func brief(message string) string {
	message = strings.Map(func(r rune) rune {
		if r < ' ' || r == '\u007f' {
			return ' '
		}
		return r
	}, message)
	if len(message) <= diagnosticSize {
		return message
	}
	n := diagnosticSize - len("...")
	for !utf8.RuneStart(message[n]) {
		n--
	}
	return message[:n] + "..."
}
