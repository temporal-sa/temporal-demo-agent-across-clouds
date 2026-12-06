package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"go.temporal.io/googleadk"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/agent"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/awstools"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/faults"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/s3storage"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

func main() {
	logger := temporalcfg.NewLogger()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Getenv, logger); err != nil {
		logger.Error("aws-worker stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, logger *slog.Logger) error {
	extStorage, err := s3storage.LoadFromEnv(ctx, getenv)
	if err != nil {
		return err
	}
	tc, cfg, sec, err := temporalcfg.Dial(ctx, getenv, logger, temporalcfg.DialOptions{
		ExternalStorage: extStorage,
	})
	if err != nil {
		return err
	}
	defer tc.Close()

	modelName, modelFactory := agent.NewModelFactory(getenv, logger)
	adkPlugin, err := googleadk.NewPlugin(googleadk.Config{
		Models: map[string]googleadk.ModelFactory{modelName: modelFactory},
	})
	if err != nil {
		return err
	}

	w := worker.New(tc, cfg.TaskQueue, worker.Options{
		DeploymentOptions: temporalcfg.DeploymentOptions(getenv),
		Plugins:           []worker.Plugin{adkPlugin},
	})
	w.RegisterWorkflow(agent.ReleaseInquiryWorkflow)
	w.RegisterWorkflow(faults.SessionFaultsWorkflow)

	awsActs := &awstools.Activities{TemporalClient: tc, DataConverter: sec.DataConverter, Getenv: getenv}
	w.RegisterActivityWithOptions(awsActs.GetTitleAssets, activity.RegisterOptions{Name: domain.ActivityGetTitleAssets})
	w.RegisterActivityWithOptions(awsActs.CheckTerritoryRights, activity.RegisterOptions{Name: domain.ActivityCheckTerritoryRights})
	w.RegisterActivityWithOptions(awsActs.ScheduleTerritoryRelease, activity.RegisterOptions{Name: domain.ActivityScheduleRelease})

	if err := w.Start(); err != nil {
		return err
	}
	defer w.Stop()

	// Amazon Bedrock AgentCore Runtime expects an HTTP server on 0.0.0.0:8080
	// answering GET /ping and POST /invocations while the Temporal Worker polls.
	var shuttingDown atomic.Bool
	srv := newAgentCoreServer(getenv, cfg.TaskQueue, &shuttingDown)
	errCh := make(chan error, 1)
	go func() {
		logger.Info("aws-worker listening", "addr", srv.Addr, "task_queue", cfg.TaskQueue, "model", modelName)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shuttingDown.Store(true)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func newAgentCoreServer(getenv func(string) string, taskQueue string, shuttingDown *atomic.Bool) *http.Server {
	port := getenv("PORT")
	if port == "" {
		port = "8080"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
		status := "Healthy"
		if shuttingDown.Load() {
			status = "HealthyBusy"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": status})
	})
	mux.HandleFunc("POST /invocations", func(w http.ResponseWriter, r *http.Request) {
		// AgentCore invokes this endpoint when Temporal Cloud wakes a microVM
		// session; tasks are pulled directly by the co-located Temporal Worker.
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":     "ok",
			"task_queue": taskQueue,
		})
	})
	return &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}
