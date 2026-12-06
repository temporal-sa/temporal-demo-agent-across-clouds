package temporalcfg

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"
	tlog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const DefaultTaskQueue = "agent-across-clouds"

type Config struct {
	Address      string
	Namespace    string
	TaskQueue    string
	GCPTaskQueue string
	UIURL        string
}

func LoadConfig(getenv func(string) string) Config {
	baseQueue := strings.TrimSpace(getenv("TEMPORAL_TASK_QUEUE"))
	if baseQueue == "" {
		baseQueue = DefaultTaskQueue
	}
	uiURL := strings.TrimRight(strings.TrimSpace(getenv("TEMPORAL_UI_URL")), "/")
	if uiURL == "" {
		uiURL = "http://localhost:8233"
	}
	return Config{
		Address:      strings.TrimSpace(getenv("TEMPORAL_ADDRESS")),
		Namespace:    strings.TrimSpace(getenv("TEMPORAL_NAMESPACE")),
		TaskQueue:    baseQueue,
		GCPTaskQueue: DeriveGCPTaskQueue(baseQueue, getenv("TEMPORAL_GCP_TASK_QUEUE")),
		UIURL:        uiURL,
	}
}

func DeriveGCPTaskQueue(baseQueue, explicit string) string {
	if q := strings.TrimSpace(explicit); q != "" {
		return q
	}
	if strings.TrimSpace(baseQueue) == "" {
		baseQueue = DefaultTaskQueue
	}
	return baseQueue + "-gcp"
}

// QueueScope hashes the base task queue into a short prefix so workspaces
// sharing one Temporal Namespace never collide on Workflow IDs.
func QueueScope(baseQueue string) string {
	sum := sha256.Sum256([]byte(baseQueue))
	return hex.EncodeToString(sum[:4])
}

// Dial connects to Temporal strictly from environment variables. DisableFile
// prevents a developer's local CLI profile from silently targeting Temporal Cloud.
func Dial(getenv func(string) string, logger *slog.Logger, plugins ...client.Plugin) (client.Client, Config, error) {
	cfg := LoadConfig(getenv)
	opts, err := envconfig.LoadClientOptions(envconfig.LoadClientOptionsRequest{
		DisableFile: true,
	})
	if err != nil {
		return nil, cfg, err
	}
	if opts.HostPort == "" {
		opts.HostPort = "localhost:7233"
	}
	if opts.Namespace == "" {
		opts.Namespace = "default"
	}
	cfg.Address = opts.HostPort
	cfg.Namespace = opts.Namespace
	opts.Logger = newSDKLogger(logger)
	if len(plugins) > 0 {
		opts.Plugins = append(opts.Plugins, plugins...)
	}
	c, err := client.Dial(opts)
	if err != nil {
		return nil, cfg, err
	}
	return c, cfg, nil
}

// DeploymentOptions enables Worker Versioning when both deployment env vars are
// injected (required by Temporal Serverless Workers on AgentCore and Cloud Run).
func DeploymentOptions(getenv func(string) string) worker.DeploymentOptions {
	name := strings.TrimSpace(getenv("TEMPORAL_DEPLOYMENT_NAME"))
	buildID := strings.TrimSpace(getenv("TEMPORAL_WORKER_BUILD_ID"))
	if name == "" || buildID == "" {
		return worker.DeploymentOptions{}
	}
	return worker.DeploymentOptions{
		UseVersioning: true,
		Version: worker.WorkerDeploymentVersion{
			DeploymentName: name,
			BuildID:        buildID,
		},
		DefaultVersioningBehavior: workflow.VersioningBehaviorPinned,
	}
}

func NewLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
}

// sdkLogger adapts slog for the Temporal SDK and softens expected retryable
// activity errors from ERROR to WARN so injected outages read as retries.
type sdkLogger struct {
	base *slog.Logger
}

func newSDKLogger(base *slog.Logger) tlog.Logger {
	if base == nil {
		base = NewLogger()
	}
	return &sdkLogger{base: base}
}

func (l *sdkLogger) Debug(msg string, keyvals ...any) { l.base.Debug(msg, keyvals...) }
func (l *sdkLogger) Info(msg string, keyvals ...any)  { l.base.Info(msg, keyvals...) }
func (l *sdkLogger) Warn(msg string, keyvals ...any)  { l.base.Warn(msg, keyvals...) }

func (l *sdkLogger) Error(msg string, keyvals ...any) {
	if msg == "Activity error." {
		l.base.Warn("activity attempt failed; Temporal will retry it", keyvals...)
		return
	}
	l.base.Error(msg, keyvals...)
}
