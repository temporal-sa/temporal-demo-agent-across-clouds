package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	cloudrunid "go.temporal.io/sdk/contrib/gcp/cloudrun/id"
	"go.temporal.io/sdk/worker"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/gcptools"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

func main() {
	logger := temporalcfg.NewLogger()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv, logger); err != nil {
		logger.Error("gcp-worker stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, logger *slog.Logger) error {
	var plugins []client.Plugin
	// CloudRunIDPlugin queries the GCP metadata server and fails outside Cloud Run.
	if getenv("CLOUD_RUN_WORKER_POOL") != "" || getenv("K_REVISION") != "" {
		plugins = append(plugins, cloudrunid.NewCloudRunIDPlugin())
	}

	// gcp-worker never configures S3 ExternalStorage or imports AWS packages.
	tc, cfg, sec, err := temporalcfg.Dial(ctx, getenv, logger, temporalcfg.DialOptions{
		Plugins: plugins,
	})
	if err != nil {
		return err
	}
	defer tc.Close()

	w := worker.New(tc, cfg.GCPTaskQueue, worker.Options{
		DeploymentOptions: temporalcfg.DeploymentOptions(getenv),
	})
	gcpActs := &gcptools.Activities{TemporalClient: tc, DataConverter: sec.DataConverter, Getenv: getenv}
	w.RegisterActivityWithOptions(gcpActs.GetAudienceDemand, activity.RegisterOptions{Name: domain.ActivityGetAudienceDemand})
	w.RegisterActivityWithOptions(gcpActs.GetComparablePerformance, activity.RegisterOptions{Name: domain.ActivityGetComparablePerformance})

	logger.Info("gcp-worker polling", "task_queue", cfg.GCPTaskQueue)
	if err := w.Start(); err != nil {
		return err
	}
	<-ctx.Done()
	w.Stop()
	return nil
}
