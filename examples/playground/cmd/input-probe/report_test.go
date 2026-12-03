package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestProbeTagsFitTheObservedWindowsTagWidth(t *testing.T) {
	tags, err := probeTags()
	if err != nil || tags[0] == 0 || tags[1] == 0 || tags[0] == tags[1] ||
		tags[0] > 0x7fffffff || tags[1] > 0x7fffffff {
		t.Fatalf("unexpected probe tags: %v, %v", tags, err)
	}
}

func TestAttributionDoesNotUseInjectedFlags(t *testing.T) {
	var report probeReport
	for _, injected := range []bool{false, true} {
		report.record(0, observation{Tag: 10, Injected: injected}, 10)
		report.record(1, observation{Tag: 20, Injected: injected}, 10)
	}
	if report.Samples != [2]int{2, 2} || report.Injected != [2]int{1, 1} ||
		report.TagOnlyCorrect != 4 || report.NoTagUnknown != 4 {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestCollectSeparatesSenderLabelsFromObserverOutput(t *testing.T) {
	var events strings.Builder
	for i := 0; i < 2*samplesPerSender; i++ {
		fmt.Fprintf(&events, "{\"tag\":%d,\"injected\":true}\n", 10+senderAt(i))
	}
	var sent int
	var counts [2][2]int
	report, err := collect(json.NewDecoder(strings.NewReader(events.String())), [2]uintptr{10, 11}, func(sample, sender int) error {
		if sample != sent || sender != []int{0, 1, 1, 0}[sent%4] {
			t.Fatalf("unexpected sender %d for sample %d", sender, sent)
		}
		counts[sender][sample%2]++
		sent++
		return nil
	})
	if err != nil || sent != 2*samplesPerSender || report.TagOnlyCorrect != sent ||
		counts != [2][2]int{{4, 4}, {4, 4}} {
		t.Fatalf("unexpected collection: %+v, %v", report, err)
	}
}

func TestCollectRejectsUnexpectedSender(t *testing.T) {
	events := json.NewDecoder(strings.NewReader(`{"tag":11}`))
	moves := 0
	_, err := collect(events, [2]uintptr{10, 11}, func(int, int) error {
		moves++
		return nil
	})
	if err == nil || moves != 1 {
		t.Fatalf("expected failure after one move, got %v after %d", err, moves)
	}
}
