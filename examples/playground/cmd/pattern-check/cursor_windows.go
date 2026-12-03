package main

import (
	"fmt"
	"unsafe"

	"github.com/aiwaki/makc/examples/playground/internal/patterns"
	"golang.org/x/sys/windows"
)

var getCursorPos = windows.NewLazySystemDLL("user32.dll").NewProc("GetCursorPos")

func cursorPosition() (patterns.Point, error) {
	var point struct{ X, Y int32 }
	ok, _, err := getCursorPos.Call(uintptr(unsafe.Pointer(&point)))
	if ok == 0 {
		return patterns.Point{}, fmt.Errorf("read cursor position: %w", err)
	}
	return patterns.Point{X: float64(point.X), Y: float64(point.Y)}, nil
}
