//go:build !windows

package main

import (
	"errors"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
)

func cursorPosition() (patterns.Point, error) {
	return patterns.Point{}, errors.New("live cursor sampling is Windows-only; stream x/y points to stdin on this system")
}
