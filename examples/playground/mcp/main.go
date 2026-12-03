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
	version   = "0.1.0"
	frameSize = 2 * 1024 * 1024
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if err := newServer(logger).Run(ctx, &mcp.StdioTransport{MaxLineLength: frameSize}); err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "makc-mcp: stdio session ended with an error")
		os.Exit(1)
	}
}
