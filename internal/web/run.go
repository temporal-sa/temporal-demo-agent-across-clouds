package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/agent"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/s3storage"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

func Run(ctx context.Context, getenv func(string) string, logger *slog.Logger) error {
	if logger == nil {
		logger = temporalcfg.NewLogger()
	}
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

	port := strings.TrimSpace(getenv("PORT"))
	if port == "" {
		port = "8080"
	}
	staticDir := strings.TrimSpace(getenv("STATIC_DIR"))
	if staticDir == "" {
		staticDir = "/srv/web"
	}
	modelName := strings.TrimSpace(getenv("GEMINI_MODEL"))
	if modelName == "" {
		modelName = agent.DefaultModel
	}

	handler := NewServer(ServerDeps{
		Temporal:         tc,
		Config:           cfg,
		Security:         sec,
		CodecServer:      LoadCodecServerConfig(getenv, cfg),
		DefaultModel:     modelName,
		StaticDir:        staticDir,
		SessionSecret:    getenv("SESSION_SECRET"),
		TrustProxyHeader: strings.EqualFold(strings.TrimSpace(getenv("TRUST_PROXY_AUTH_HEADERS")), "true"),
		ShutdownCtx:      ctx,
		Logger:           logger,
	})

	srv := &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("web server listening", "addr", srv.Addr, "aws_task_queue", cfg.TaskQueue, "gcp_task_queue", cfg.GCPTaskQueue)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}
