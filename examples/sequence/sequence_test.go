package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/aiwaki/makc"
)

func TestDryRunDoesNotOpenBackend(t *testing.T) {
	const text = "private-dry-run-text"
	var output bytes.Buffer
	err := run([]string{"-dry-run", "-click", "-text", text}, &output, func(context.Context, ...makc.Option) (*makc.Client, error) {
		t.Fatal("dry run tried to open a backend")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	report := output.String()
	for _, want := range []string{"dry run: 5 steps", "step 1: pause", "relative-move", "mouse-buttons", "unicode-text"} {
		if !strings.Contains(report, want) {
			t.Errorf("report is missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, text) {
		t.Fatal("report contains the input text")
	}
}

func TestSequenceRejectsPositionalArgumentsBeforeOpening(t *testing.T) {
	var output bytes.Buffer
	err := run([]string{"unexpected", "-dry-run"}, &output, func(context.Context, ...makc.Option) (*makc.Client, error) {
		t.Fatal("an unparsed dry-run flag reached the real backend path")
		return nil, nil
	})
	if err == nil || !strings.Contains(err.Error(), "positional arguments") {
		t.Fatalf("got %v, want a positional arguments error", err)
	}
}
