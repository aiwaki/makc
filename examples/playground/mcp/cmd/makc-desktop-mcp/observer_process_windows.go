package main

import (
	"context"
	"os/exec"
	"syscall"
)

func observerCommand(ctx context.Context, helper string, args ...string) *exec.Cmd {
	const createNoWindow = 0x08000000
	cmd := exec.CommandContext(ctx, helper, args...)
	// A console window could take focus away from the selected application.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd
}
