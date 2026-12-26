package engine

import (
	"fmt"
	"time"

	"github.com/aiwaki/makc"
)

// PreviewEvent describes an action for the native demo's own test surface.
// Coordinates are local to the preview and start at (0, 0).
type PreviewEvent struct {
	Kind    string `json:"kind"`
	Step    int    `json:"step"`
	Name    string `json:"name,omitempty"`
	State   string `json:"state,omitempty"`
	X       int    `json:"x,omitempty"`
	Y       int    `json:"y,omitempty"`
	DelayMS int    `json:"delayMs,omitempty"`
	Delta   int    `json:"delta,omitempty"`
}

func PreparePreview(steps []Step) ([]PreviewEvent, error) {
	sequence, inspection, err := Compile(steps)
	if err != nil {
		return nil, err
	}
	events := make([]PreviewEvent, 0, len(steps)*2)
	point := 1
	for i, step := range sequence.Steps {
		for _, mouse := range step.Mouse {
			event := PreviewEvent{Step: i + 1}
			switch mouse.Kind {
			case makc.MouseEventMove:
				event.Kind = "move"
				event.X, event.Y = inspection.Path[point].X, inspection.Path[point].Y
				point++
			case makc.MouseEventButton:
				event.Kind, event.Name, event.State = "button", mouse.Button.String(), mouse.State.String()
			case makc.MouseEventWheel:
				event.Kind, event.Name, event.Delta = "scroll", "vertical", mouse.Delta
			case makc.MouseEventHWheel:
				event.Kind, event.Name, event.Delta = "scroll", "horizontal", mouse.Delta
			default:
				return nil, &Problem{Step: i, Message: "Unsupported mouse event in native preview."}
			}
			events = append(events, event)
		}
		for _, key := range step.Keyboard {
			event := PreviewEvent{Step: i + 1}
			switch key.Kind {
			case makc.KeyboardEventKey:
				name := key.Key.String()
				if name == "unknown" {
					name = fmt.Sprintf("0x%X", uint16(key.Key))
				}
				event.Kind, event.Name, event.State = "key", name, key.State.String()
			case makc.KeyboardEventText:
				event.Kind, event.Name = "text", key.Text
			default:
				return nil, &Problem{Step: i, Message: "Unsupported keyboard event in native preview."}
			}
			events = append(events, event)
		}
		if step.Kind == makc.InputStepPause {
			events = append(events, PreviewEvent{
				Kind: "pause", Step: i + 1, DelayMS: int(step.Duration / time.Millisecond),
			})
		}
	}
	return events, nil
}
