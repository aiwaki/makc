package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
)

func exportFeatures(input io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 1024), 512*1024)
	encoder := json.NewEncoder(output)
	record := 0
	for scanner.Scan() {
		record++
		var stroke struct {
			Session string        `json:"session"`
			Label   string        `json:"label"`
			Points  []pointRecord `json:"points"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &stroke); err != nil {
			return fmt.Errorf("stroke %d: %w", record, err)
		}
		if strings.TrimSpace(stroke.Session) == "" || !validName(stroke.Label) {
			return fmt.Errorf("stroke %d requires a session and a valid label", record)
		}
		points := make([]patterns.Point, len(stroke.Points))
		for i, raw := range stroke.Points {
			p, ok := raw.point()
			if !ok {
				return fmt.Errorf("stroke %d, point %d: expected x and y", record, i+1)
			}
			points[i] = p
		}
		features, err := patterns.Features(points)
		if err != nil {
			return fmt.Errorf("stroke %d: %w", record, err)
		}
		if err := encoder.Encode(struct {
			Session  string    `json:"session"`
			Label    string    `json:"label"`
			Features []float64 `json:"features"`
		}{stroke.Session, stroke.Label, features[:]}); err != nil {
			return err
		}
	}
	return scanner.Err()
}
