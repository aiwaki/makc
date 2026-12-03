package main

import (
	"slices"
	"testing"
	"time"
)

type gestureTrial struct {
	started, finished, deadline time.Time
	matches                     []time.Time
}

type gestureReport struct {
	Trials           int       `json:"trials"`
	Matched          int       `json:"matched"`
	Missed           int       `json:"missed"`
	FalseMatchTrials int       `json:"false_match_trials"`
	FalseMatchEvents int       `json:"false_match_events"`
	LatencyMS        []float64 `json:"latency_ms,omitempty"`
}

func summarizeGestureTrials(expect bool, trials []gestureTrial) gestureReport {
	report := gestureReport{Trials: len(trials)}
	for _, trial := range trials {
		var first time.Time
		falseMatches := 0
		for _, match := range trial.matches {
			if !expect || match.Before(trial.started) || !match.Before(trial.deadline) {
				falseMatches++
			} else if first.IsZero() || match.Before(first) {
				first = match
			}
		}
		if falseMatches != 0 {
			report.FalseMatchTrials++
			report.FalseMatchEvents += falseMatches
		}
		if !first.IsZero() {
			report.Matched++
			report.LatencyMS = append(report.LatencyMS, float64(first.Sub(trial.finished))/float64(time.Millisecond))
		} else if expect {
			report.Missed++
		}
	}
	return report
}

func TestSummarizeGestureTrials(t *testing.T) {
	start := time.Unix(1, 0)
	finish := start.Add(80 * time.Millisecond)
	end := finish.Add(400 * time.Millisecond)
	trials := []gestureTrial{
		{started: start, finished: finish, deadline: end, matches: []time.Time{
			start.Add(-time.Millisecond), start, finish, end,
		}},
		{started: start, finished: finish, deadline: end, matches: []time.Time{finish.Add(17 * time.Millisecond)}},
		{started: start, finished: finish, deadline: end},
	}
	got := summarizeGestureTrials(true, trials)
	if got.Trials != 3 || got.Matched != 2 || got.Missed != 1 || got.FalseMatchTrials != 1 ||
		got.FalseMatchEvents != 2 || !slices.Equal(got.LatencyMS, []float64{-80, 17}) {
		t.Fatalf("positive trials: %+v", got)
	}
	got = summarizeGestureTrials(false, trials)
	if got.Trials != 3 || got.Matched != 0 || got.Missed != 0 || got.FalseMatchTrials != 2 ||
		got.FalseMatchEvents != 5 || len(got.LatencyMS) != 0 {
		t.Fatalf("negative trials: %+v", got)
	}
}
