package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	version   = "0.2.0"
	frameSize = 2 * 1024 * 1024
)

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) == 2 && os.Args[1] == "--version" {
			fmt.Fprintln(os.Stdout, "makc-mcp", version)
			return
		}
		fmt.Fprintln(os.Stderr, "Usage: makc-mcp [--version]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := newServer(logger).Run(ctx, &mcp.StdioTransport{MaxLineLength: frameSize}); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "makc-mcp: stdio session ended with an error")
		os.Exit(1)
	}
}
