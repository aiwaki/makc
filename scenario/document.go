// Package scenario decodes, plans and simulates makc JSON v1 documents.
// It never opens a desktop or sends system input. Decode with ReadDocument
// for replay or ReadAnalysisScenario for larger offline plans. Compile and
// Inspect check step values; simulation faults never change the compiled input.
package scenario

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"
)

// Version is the supported JSON document version.
const Version = 1

//go:embed v1.schema.json
var schemaJSON string

// Schema returns the JSON Schema for v1 analysis. Replay uses the same
// shapes with MaxSteps instead of MaxAnalysisSteps. File sizes, registered
// names, pause totals and fault locations still require runtime checks.
func Schema() string { return schemaJSON }

// Document is the versioned exchange format. Use ReadDocument for untrusted
// streams so the byte limit applies before buffering.
type Document struct {
	Version int    `json:"version"`
	Steps   []Step `json:"steps"`
	Fault   *Fault `json:"fault,omitempty"`
}

// UnmarshalJSON applies the same strict replay decoder as ReadDocument.
func (d *Document) UnmarshalJSON(data []byte) error {
	doc, err := ReadDocument(bytes.NewReader(data))
	if err == nil {
		*d = doc
	}
	return err
}

// SimulationFault returns the optional simulation settings, or no fault.
func (d Document) SimulationFault() Fault {
	if d.Fault == nil {
		return Fault{}
	}
	return *d.Fault
}

// ReadScenario decodes the replay profile and discards editor fault settings.
func ReadScenario(input io.Reader) ([]Step, error) {
	document, err := ReadDocument(input)
	return document.Steps, err
}

// ReadDocument decodes a bounded v1 export. Call Compile to validate values.
func ReadDocument(input io.Reader) (Document, error) { return readDocument(input, replayLimits) }

// ReadAnalysisScenario decodes a larger document for offline inspection only.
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
	if input == nil {
		return Document{}, errors.New("expected a scenario reader")
	}
	data, err := io.ReadAll(io.LimitReader(input, limits.bytes+1))
	if err != nil {
		return Document{}, fmt.Errorf("read scenario: %w", err)
	}
	if int64(len(data)) > limits.bytes {
		return Document{}, fmt.Errorf("scenario file exceeds %d KiB", limits.bytes/1024)
	}
	if !utf8.Valid(data) || !validEscapes(data) {
		return Document{}, errors.New("invalid scenario: expected UTF-8")
	}
	fields, err := object(data, "version", "steps", "fault")
	if err != nil {
		return Document{}, fmt.Errorf("invalid scenario: %w", err)
	}
	if !bytes.Equal(fields["version"], []byte("1")) {
		return Document{}, errors.New("expected a version 1 scenario")
	}
	doc := Document{Version: Version, Steps: []Step{}}
	if raw, ok := fields["fault"]; ok {
		f, err := object(raw, "mode", "step", "accepted")
		if err != nil {
			return Document{}, fmt.Errorf("invalid simulation fault: %w", err)
		}
		if err := json.Unmarshal(raw, &doc.Fault); err != nil {
			return Document{}, errors.New("invalid simulation fault")
		}
		switch doc.Fault.Mode {
		case "none":
		case "partial", "cancel":
			if f["step"] == nil || doc.Fault.Step < 0 || doc.Fault.Accepted < 0 {
				return Document{}, errors.New("expected a nonnegative fault step and accepted count")
			}
		default:
			return Document{}, errors.New("unknown fault mode")
		}
	}
	d := json.NewDecoder(bytes.NewReader(fields["steps"]))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return Document{}, errors.New("expected a steps array")
	}
	for d.More() {
		i := len(doc.Steps)
		if i >= limits.steps {
			return Document{}, fmt.Errorf("expected no more than %d steps", limits.steps)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return Document{}, fmt.Errorf("invalid scenario: %w", err)
		}
		step, err := decodeStep(raw)
		if err != nil {
			return Document{}, &documentStepError{i, err}
		}
		doc.Steps = append(doc.Steps, step)
	}
	return doc, nil
}

// encoding/json alone accepts duplicate names and case-insensitive matches.
// Keep the original raw values until exact names and shape are known.
func object(data []byte, allowed ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("expected an object")
	}
	fields := make(map[string]json.RawMessage, len(allowed))
	for d.More() {
		tok, err := d.Token()
		name, ok := tok.(string)
		if err != nil || !ok {
			return nil, errors.New("expected a field name")
		}
		if !slices.Contains(allowed, name) {
			return nil, fmt.Errorf("json: unknown field %.64q", name)
		}
		if _, ok := fields[name]; ok {
			return nil, fmt.Errorf("duplicate field %q", name)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, errors.New("invalid JSON value")
		}
		if bytes.Equal(raw, []byte("null")) {
			if name == "steps" {
				return nil, errors.New("expected a steps array")
			}
			return nil, fmt.Errorf("field %q cannot be null", name)
		}
		fields[name] = raw
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil, errors.New("incomplete object")
	}
	if err := d.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after JSON value")
	}
	return fields, nil
}

var stepFields = map[string][]string{
	"move":   {"x", "y", "relative"},
	"mouse":  {"button", "action"},
	"key":    {"key", "action"},
	"pause":  {"delayMs"},
	"text":   {"text"},
	"scroll": {"axis", "delta"},
}

func decodeStep(raw []byte) (Step, error) {
	fields, err := object(raw, "kind", "action", "x", "y", "relative", "button", "key", "delayMs", "text", "delta", "axis")
	if err != nil {
		return Step{}, err
	}
	var s Step
	if err := json.Unmarshal(raw, &s); err != nil {
		return Step{}, errors.New("json: cannot unmarshal step field type or number")
	}
	allowed, ok := stepFields[s.Kind]
	if !ok {
		return Step{}, errors.New("unknown step type")
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if name != "kind" && !slices.Contains(allowed, name) {
			return Step{}, fmt.Errorf("unexpected field %q for %s", name, s.Kind)
		}
	}
	return s, nil
}

// encoding/json silently replaces unpaired UTF-16 escapes with U+FFFD.
// Reject them instead of changing the text that would later be typed.
func validEscapes(data []byte) bool {
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\\')
		if i < 0 {
			return true
		}
		data = data[i:]
		if len(data) < 2 {
			return false
		}
		if data[1] != 'u' {
			data = data[2:]
			continue
		}
		if len(data) < 6 {
			return false
		}
		n, err := strconv.ParseUint(string(data[2:6]), 16, 16)
		if err != nil || n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		data = data[6:]
		if n >= 0xd800 && n <= 0xdbff {
			if len(data) < 6 || data[0] != '\\' || data[1] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(data[2:6]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			data = data[6:]
		}
	}
	return true
}
