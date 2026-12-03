// Command preview prepares a validated event list for the local AppKit demo.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
)

func main() {
	if err := prepare(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "preview: %v\n", err)
		os.Exit(1)
	}
}

func prepare(input io.Reader, output io.Writer) error {
	steps, err := engine.ReadScenario(input)
	if err != nil {
		return err
	}
	events, err := engine.PreparePreview(steps)
	if err != nil {
		problem := engine.DescribeError(err)
		if problem.Step >= 0 {
			return fmt.Errorf("step %d: %s", problem.Step+1, problem.Message)
		}
		return err
	}
	return json.NewEncoder(output).Encode(events)
}
