package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/web"
)

func main() {
	logger := temporalcfg.NewLogger()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := web.Run(ctx, os.Getenv, logger); err != nil {
		logger.Error("web server stopped with error", "error", err)
		os.Exit(1)
	}
}
