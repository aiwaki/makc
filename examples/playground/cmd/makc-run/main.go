// Command makc-run reviews and runs a Playground export on the local desktop.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"time"

	"github.com/aiwaki/makc/examples/playground/internal/engine"
	"github.com/aiwaki/makc/examples/playground/internal/replaygate"
)

const usage = "Usage: makc-run <scenario.json>\nFor dry-run only: go run ./examples/playground/cmd/inspect <scenario.json>"

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help") {
		fmt.Println(usage)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "makc-run: %v\n", err)
		if errors.Is(err, context.Canceled) {
			os.Exit(130)
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("makc-run", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	gate := flags.String("gate", "", "coordinate startup with makc-play")
	if err := flags.Parse(args); err != nil {
		return err
	}
	args = flags.Args()
	if len(args) != 1 || args[0] == "-" {
		return errors.New(usage)
	}
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return errors.New("review and confirmation require an interactive terminal")
	}
	file, err := os.Open(args[0])
	if err != nil {
		return err
	}
	steps, readErr := engine.ReadScenario(file)
	if err := errors.Join(readErr, file.Close()); err != nil {
		return err
	}
	return (runner{input: os.Stdin, output: os.Stdout, open: openDesktop, leadTime: 3 * time.Second, gate: replaygate.Dir(*gate)}).
		execute(ctx, runtime.GOOS, steps)
}
