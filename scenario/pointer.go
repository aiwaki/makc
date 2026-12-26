package scenario

import (
	"errors"
	"fmt"

	"github.com/aiwaki/makc"
)

// PointerSample describes an application-local observation. AtMS is the
// elapsed time from the start of the take. Leave Button and Action empty
// for a move. Otherwise specify a button and "down" or "up".
type PointerSample struct {
	AtMS   int    `json:"atMs"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Button string `json:"button,omitempty"`
	Action string `json:"action,omitempty"`
}

// RecordPointer builds a balanced v1 replay from a bounded take supplied
// by the caller. It opens no listener. Collect only after explicit opt-in
// in a visible application surface and discard the take on loss of focus.
// Coordinates are used as supplied; no screen mapping or playback occurs.
// A failure never returns a truncated drag or an executable prefix.
func RecordPointer(samples []PointerSample) (Document, error) {
	if len(samples) == 0 || len(samples) > MaxSteps {
		return Document{}, fmt.Errorf("expected 1 to %d pointer samples", MaxSteps)
	}
	down := make(map[makc.MouseButton]bool)
	var last PointerSample
	doc := Document{Version: Version}
	for i, p := range samples {
		if p.AtMS < last.AtMS || p.AtMS > int(replayLimits.totalPause.Milliseconds()) {
			return Document{}, fmt.Errorf("sample %d: elapsed times must be nondecreasing and within 15 seconds", i+1)
		}
		// Split a long stationary interval without losing time or violating
		// the per-pause limit. Pauses precede the event they delay.
		for gap := p.AtMS - last.AtMS; gap > 0; {
			ms := min(gap, 5000)
			doc.Steps = append(doc.Steps, Step{Kind: "pause", DelayMS: &ms})
			gap -= ms
		}
		if i == 0 || p.X != last.X || p.Y != last.Y {
			doc.Steps = append(doc.Steps, Step{Kind: "move", X: &p.X, Y: &p.Y})
		}
		if p.Button != "" || p.Action != "" {
			button, err := makc.ParseMouseButton(p.Button)
			if err != nil || (p.Action != "down" && p.Action != "up") || down[button] == (p.Action == "down") {
				return Document{}, fmt.Errorf("sample %d: invalid or unmatched button transition", i+1)
			}
			down[button] = p.Action == "down"
			doc.Steps = append(doc.Steps, Step{Kind: "mouse", Button: button.String(), Action: p.Action})
		}
		if len(doc.Steps) > MaxSteps {
			return Document{}, fmt.Errorf("recording exceeds %d steps including delays", MaxSteps)
		}
		last = p
	}
	for _, held := range down {
		if held {
			return Document{}, errors.New("recording ended with a button held")
		}
	}
	if _, err := Inspect(doc.Steps); err != nil {
		return Document{}, err
	}
	return doc, nil
}
