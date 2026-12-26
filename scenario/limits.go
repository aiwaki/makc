package scenario

import "time"

// Byte and step caps for the replay and analysis profiles.
const (
	MaxScenarioBytes         = 64 * 1024
	MaxSteps                 = 64
	MaxAnalysisScenarioBytes = 1024 * 1024
	MaxAnalysisSteps         = 1024
)

type scenarioLimits struct {
	bytes      int64
	steps      int
	totalPause time.Duration
}

var (
	replayLimits   = scenarioLimits{MaxScenarioBytes, MaxSteps, 15 * time.Second}
	analysisLimits = scenarioLimits{MaxAnalysisScenarioBytes, MaxAnalysisSteps, 0}
)
