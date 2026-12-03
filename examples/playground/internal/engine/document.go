package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type Document struct {
	Steps []Step          `json:"steps"`
	Fault json.RawMessage `json:"fault,omitempty"`
}

// ReadScenario decodes the versioned export. Validation is separate; an
// application's own review determines how the scenario may be used.
func ReadScenario(input io.Reader) ([]Step, error) {
	document, err := ReadDocument(input)
	return document.Steps, err
}

// ReadDocument retains the editor's optional fault settings without making
// them part of the native dry-run or replay.
func ReadDocument(input io.Reader) (Document, error) {
	return readDocument(input, replayLimits)
}

// ReadAnalysisScenario decodes a version 1 document for offline inspection only.
func ReadAnalysisScenario(input io.Reader) ([]Step, error) {
	document, err := readDocument(input, analysisLimits)
	return document.Steps, err
}

type documentStepError struct {
	index int
	err   error
}

func (e *documentStepError) Error() string { return fmt.Sprintf("step %d: %v", e.index+1, e.err) }
func (e *documentStepError) Unwrap() error { return e.err }

func readDocument(input io.Reader, limits scenarioLimits) (Document, error) {
	data, err := io.ReadAll(io.LimitReader(input, limits.bytes+1))
	if err != nil {
		return Document{}, fmt.Errorf("read scenario: %w", err)
	}
	if int64(len(data)) > limits.bytes {
		return Document{}, fmt.Errorf("scenario file exceeds %d KiB", limits.bytes/1024)
	}
	var document struct {
		Version int               `json:"version"`
		Steps   []json.RawMessage `json:"steps"`
		Fault   json.RawMessage   `json:"fault"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return Document{}, fmt.Errorf("invalid scenario: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return Document{}, errors.New("invalid scenario: unexpected data after JSON value")
	}
	if document.Version != 1 {
		return Document{}, errors.New("expected a version 1 scenario")
	}
	if document.Steps == nil {
		return Document{}, errors.New("expected a steps array")
	}
	if len(document.Steps) > limits.steps {
		return Document{}, fmt.Errorf("expected no more than %d steps", limits.steps)
	}
	steps := make([]Step, len(document.Steps))
	for i, raw := range document.Steps {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&steps[i]); err != nil {
			return Document{}, &documentStepError{index: i, err: err}
		}
	}
	return Document{Steps: steps, Fault: document.Fault}, nil
}
