//go:build !windows

package main

import (
	"context"
	"os/exec"
)

func observerCommand(ctx context.Context, helper string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, helper, args...)
}
