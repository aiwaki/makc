package main

import (
	"encoding/json"
	"fmt"
)

type probeReport struct {
	Samples        [2]int `json:"samplesPerSender"`
	Injected       [2]int `json:"injectedPerSender"`
	LowerIntegrity [2]int `json:"lowerIntegrityPerSender"`
	TagOnlyCorrect int    `json:"tagOnlyCorrect"`
	NoTagUnknown   int    `json:"withoutTagUnknown"`
}

func senderAt(sample int) int {
	// Each sender gets both positions with the same frequency.
	return (sample + sample/2) % 2
}

func collect(decoder *json.Decoder, tags [2]uintptr, send func(sample, sender int) error) (probeReport, error) {
	var report probeReport
	for i := 0; i < 2*samplesPerSender; i++ {
		sender := senderAt(i)
		if err := send(i, sender); err != nil {
			return report, fmt.Errorf("sample %d send: %w", i+1, err)
		}
		var event observation
		if err := decoder.Decode(&event); err != nil {
			return report, fmt.Errorf("sample %d was not observed: %w", i+1, err)
		}
		if event.Ready || event.Tag != tags[sender] {
			return report, fmt.Errorf("sample %d: observation did not match the test sender", i+1)
		}
		report.record(sender, event, tags[0])
	}
	return report, nil
}

func (r *probeReport) record(sender int, event observation, ownTag uintptr) {
	r.Samples[sender]++
	if event.Injected {
		r.Injected[sender]++
	}
	if event.LowerIntegrity {
		r.LowerIntegrity[sender]++
	}
	if own, known := identify(ownTag, event.Tag); known && own == (sender == 0) {
		r.TagOnlyCorrect++
	}
	// Withhold the tag from the predictor, not from the real OS event.
	if _, known := identify(ownTag, 0); !known {
		r.NoTagUnknown++
	}
}

func identify(ownTag, seenTag uintptr) (own, known bool) {
	if ownTag == 0 || seenTag == 0 {
		return false, false
	}
	return seenTag == ownTag, true
}
