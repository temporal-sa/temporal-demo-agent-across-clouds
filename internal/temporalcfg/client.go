package temporalcfg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"strings"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/envconfig"
	"go.temporal.io/sdk/converter"
	tlog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/payloadcodec"
)

const DefaultTaskQueue = "agent-across-clouds"

type Config struct {
	Address      string
	Namespace    string
	TaskQueue    string
	GCPTaskQueue string
	UIURL        string
}

type DialOptions struct {
	ExternalStorage converter.ExternalStorage
	Plugins         []client.Plugin
}

// DataSecurity holds the active client-side payload encryption codec and
// external storage configuration resolved from environment variables.
type DataSecurity struct {
	Codec            converter.PayloadCodec
	DataConverter    converter.DataConverter
	FailureConverter converter.FailureConverter
	ExternalStorage  converter.ExternalStorage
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
func Dial(ctx context.Context, getenv func(string) string, logger *slog.Logger, dialOpts DialOptions) (client.Client, Config, DataSecurity, error) {
	if logger == nil {
		logger = NewLogger()
	}
	cfg := LoadConfig(getenv)
	sec := DataSecurity{
		DataConverter:    converter.GetDefaultDataConverter(),
		FailureConverter: temporal.GetDefaultFailureConverter(),
	}

	opts, err := envconfig.LoadClientOptions(envconfig.LoadClientOptionsRequest{
		DisableFile: true,
	})
	if err != nil {
		return nil, cfg, sec, err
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

	codec, err := payloadcodec.LoadMLKEM768CodecFromEnv(getenv)
	if err != nil {
		return nil, cfg, sec, err
	}
	if codec != nil {
		sec.Codec = codec
		sec.DataConverter = converter.NewCodecDataConverter(converter.GetDefaultDataConverter(), codec)
		opts.DataConverter = sec.DataConverter
		// Encrypt Failure messages and stack traces into Failure.EncodedAttributes so
		// application error strings never appear in plaintext in Workflow History.
		sec.FailureConverter = temporal.NewDefaultFailureConverter(temporal.DefaultFailureConverterOptions{
			DataConverter:          sec.DataConverter,
			EncodeCommonAttributes: true,
		})
		opts.FailureConverter = sec.FailureConverter
		logger.Info("ML-KEM-768 payload and failure encryption enabled", "key_id", codec.KeyID())
	}

	if len(dialOpts.ExternalStorage.Drivers) > 0 {
		sec.ExternalStorage = dialOpts.ExternalStorage
		opts.ExternalStorage = dialOpts.ExternalStorage
		logger.Info("external storage (claim-check) enabled",
			"drivers", len(dialOpts.ExternalStorage.Drivers),
			"threshold_bytes", dialOpts.ExternalStorage.PayloadSizeThreshold,
		)
	}

	if len(dialOpts.Plugins) > 0 {
		opts.Plugins = append(opts.Plugins, dialOpts.Plugins...)
	}
	c, err := client.Dial(opts)
	if err != nil {
		return nil, cfg, sec, err
	}
	return c, cfg, sec, nil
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
