//go:build js && wasm

package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"syscall/js"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/scenario"
)

var playgroundVersion = "dev"

type request struct {
	Steps []engine.Step `json:"steps"`
	Fault engine.Fault  `json:"fault"`
}

type response struct {
	Inspection *engine.Inspection `json:"inspection,omitempty"`
	Trace      *engine.Trace      `json:"trace,omitempty"`
	Document   *engine.Document   `json:"document,omitempty"`
	Problem    *engine.Problem    `json:"problem,omitempty"`
}

func publish(id int, result response) {
	data, err := json.Marshal(result)
	if err != nil {
		data = []byte(`{"problem":{"step":-1,"message":"Could not encode the result."}}`)
	}
	js.Global().Call("postMessage", map[string]any{"type": "result", "id": id, "data": string(data)})
}

func decode(args []js.Value) (int, request, bool) {
	id := args[0].Int()
	var req request
	if err := json.Unmarshal([]byte(args[1].String()), &req); err != nil {
		publish(id, response{Problem: &engine.Problem{Step: -1, Message: "Invalid scenario data."}})
		return id, req, false
	}
	return id, req, true
}

func main() {
	var mu sync.Mutex
	var active context.CancelFunc

	decodeDocument := js.FuncOf(func(_ js.Value, args []js.Value) any {
		id := args[0].Int()
		document, err := engine.ReadDocument(strings.NewReader(args[1].String()))
		if err != nil {
			publish(id, response{Problem: engine.DescribeError(err)})
		} else {
			publish(id, response{Document: &document})
		}
		return nil
	})
	plan := js.FuncOf(func(_ js.Value, args []js.Value) any {
		id, req, ok := decode(args)
		if !ok {
			return nil
		}
		inspection, err := engine.Inspect(req.Steps)
		if err != nil {
			publish(id, response{Problem: engine.DescribeError(err)})
		} else {
			publish(id, response{Inspection: &inspection})
		}
		return nil
	})
	run := js.FuncOf(func(_ js.Value, args []js.Value) any {
		id, req, ok := decode(args)
		if !ok {
			return nil
		}
		mu.Lock()
		if active != nil {
			mu.Unlock()
			publish(id, response{Problem: &engine.Problem{Step: -1, Message: "A simulation is already running."}})
			return nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		active = cancel
		mu.Unlock()
		go func() {
			trace, err := engine.Simulate(ctx, req.Steps, req.Fault)
			cancel()
			mu.Lock()
			active = nil
			mu.Unlock()
			if err != nil {
				publish(id, response{Problem: engine.DescribeError(err)})
			} else {
				publish(id, response{Trace: &trace})
			}
		}()
		return nil
	})
	stop := js.FuncOf(func(_ js.Value, _ []js.Value) any {
		mu.Lock()
		defer mu.Unlock()
		if active != nil {
			active()
		}
		return nil
	})
	record := js.FuncOf(func(_ js.Value, args []js.Value) any {
		id, raw := args[0].Int(), args[1].String()
		var samples []scenario.PointerSample
		if len(raw) > scenario.MaxScenarioBytes || json.Unmarshal([]byte(raw), &samples) != nil {
			publish(id, response{Problem: &engine.Problem{Step: -1, Message: "Invalid pointer take."}})
			return nil
		}
		doc, err := scenario.RecordPointer(samples)
		if err != nil {
			publish(id, response{Problem: scenario.DescribeError(err)})
		} else {
			publish(id, response{Document: &doc})
		}
		return nil
	})
	js.Global().Set("makcPlayground", map[string]any{"import": decodeDocument, "plan": plan, "run": run, "stop": stop, "record": record})
	js.Global().Call("postMessage", map[string]any{"type": "ready", "version": playgroundVersion})
	select {}
}
