package payloadcodec

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"go.temporal.io/sdk/contrib/aws/s3driver"
	"go.temporal.io/sdk/contrib/aws/s3driver/awssdkv2"
	"go.temporal.io/sdk/converter"
)

const (
	DefaultThresholdBytes = 256 * 1024
	// Keep small cross-cloud GCP tool inputs (~60B) inline so gcp-worker never
	// needs AWS credentials or S3 access to read its Activity inputs.
	MinThresholdBytes = 2048
)

// LoadS3ExternalStorageFromEnv configures Temporal External Storage (claim-check)
// backed by S3 when EXTERNAL_STORAGE_S3_BUCKET is set. Only AWS components
// (aws-worker and web) call this; gcp-worker stays AWS-free.
func LoadS3ExternalStorageFromEnv(ctx context.Context, getenv func(string) string) (converter.ExternalStorage, error) {
	bucket := strings.TrimSpace(getenv("EXTERNAL_STORAGE_S3_BUCKET"))
	if bucket == "" {
		return converter.ExternalStorage{}, nil
	}

	threshold := DefaultThresholdBytes
	if raw := strings.TrimSpace(getenv("EXTERNAL_STORAGE_THRESHOLD_BYTES")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < MinThresholdBytes {
			return converter.ExternalStorage{}, fmt.Errorf("EXTERNAL_STORAGE_THRESHOLD_BYTES must be an integer >= %d", MinThresholdBytes)
		}
		threshold = parsed
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return converter.ExternalStorage{}, fmt.Errorf("load AWS config for s3driver: %w", err)
	}

	var s3Opts []func(*s3.Options)
	if endpoint := strings.TrimSpace(getenv("EXTERNAL_STORAGE_S3_ENDPOINT")); endpoint != "" {
		s3Opts = append(s3Opts, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		})
	}

	s3Client := s3.NewFromConfig(awsCfg, s3Opts...)
	driver, err := s3driver.NewDriver(s3driver.Options{
		Client: awssdkv2.NewClient(s3Client),
		Bucket: s3driver.StaticBucket(bucket),
	})
	if err != nil {
		return converter.ExternalStorage{}, fmt.Errorf("create s3driver: %w", err)
	}

	return converter.ExternalStorage{
		Drivers:              []converter.StorageDriver{driver},
		PayloadSizeThreshold: threshold,
	}, nil
}
