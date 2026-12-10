package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"moha/internal/moha"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := moha.Run(ctx); err != nil {
		slog.Error("moha stopped", "error", err)
		os.Exit(1)
	}
}
