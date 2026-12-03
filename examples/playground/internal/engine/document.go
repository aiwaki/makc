package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const MaxScenarioBytes = 64 * 1024

// ReadScenario decodes the versioned export. Validation is separate; an
// application's own review determines how the scenario may be used.
func ReadScenario(input io.Reader) ([]Step, error) {
	data, err := io.ReadAll(io.LimitReader(input, MaxScenarioBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read scenario: %w", err)
	}
	if len(data) > MaxScenarioBytes {
		return nil, errors.New("scenario file exceeds 64 KiB")
	}
	var document struct {
		Version int               `json:"version"`
		Steps   []json.RawMessage `json:"steps"`
		Fault   json.RawMessage   `json:"fault"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("invalid scenario: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid scenario: unexpected data after JSON value")
	}
	if document.Version != 1 {
		return nil, errors.New("expected a version 1 scenario")
	}
	if document.Steps == nil {
		return nil, errors.New("expected a steps array")
	}
	if len(document.Steps) > MaxSteps {
		return nil, fmt.Errorf("expected no more than %d steps", MaxSteps)
	}
	steps := make([]Step, len(document.Steps))
	for i, raw := range document.Steps {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&steps[i]); err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return steps, nil
}
