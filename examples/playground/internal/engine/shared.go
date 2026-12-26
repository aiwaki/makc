// Package engine adapts the shared JSON v1 contract to the Playground's
// private preview API. Keep decoding, compilation and simulation in scenario.
package engine

import (
	"context"
	"io"

	"github.com/aiwaki/makc"
	"github.com/aiwaki/makc/scenario"
)

type (
	Step          = scenario.Step
	Inspection    = scenario.Inspection
	Document      = scenario.Document
	Problem       = scenario.Problem
	Trace         = scenario.Trace
	TraceEvent    = scenario.TraceEvent
	Fault         = scenario.Fault
	BatchLocation = scenario.BatchLocation
	PathPoint     = scenario.PathPoint
)

const (
	MaxSteps                 = scenario.MaxSteps
	MaxScenarioBytes         = scenario.MaxScenarioBytes
	MaxAnalysisSteps         = scenario.MaxAnalysisSteps
	MaxAnalysisScenarioBytes = scenario.MaxAnalysisScenarioBytes
)

func ReadDocument(in io.Reader) (Document, error)                  { return scenario.ReadDocument(in) }
func ReadScenario(in io.Reader) ([]Step, error)                    { return scenario.ReadScenario(in) }
func ReadAnalysisScenario(in io.Reader) ([]Step, error)            { return scenario.ReadAnalysisScenario(in) }
func Inspect(steps []Step) (Inspection, error)                     { return scenario.Inspect(steps) }
func InspectAnalysis(steps []Step) (Inspection, error)             { return scenario.InspectAnalysis(steps) }
func Compile(steps []Step) (makc.InputSequence, Inspection, error) { return scenario.Compile(steps) }
func DescribeError(err error) *Problem                             { return scenario.DescribeError(err) }
func Simulate(ctx context.Context, steps []Step, fault Fault) (Trace, error) {
	return scenario.Simulate(ctx, steps, fault)
}
