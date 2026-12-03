//go:build !darwin && !linux && !windows

package main

import "os"

func isTerminal(*os.File) bool { return false }
