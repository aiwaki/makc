//go:build unix

package main

import (
	"os"
	"syscall"
)

const compareSelectionIdentity = true

func openSelectionFile(path string) (*os.File, error) {
	// A replacement special file must not block opening before the descriptor is checked.
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
