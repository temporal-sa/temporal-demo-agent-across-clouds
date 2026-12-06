# Deploying `gcp-worker` on GCP Cloud Run Worker Pools

Until `tmprl-demo.cloud` supports GCP Cloud Run components directly in `DemoProject`, deploy `gcp-worker` manually as a [Temporal Serverless Worker on GCP Cloud Run](https://docs.temporal.io/production-deployment/serverless/cloud-run).

`gcp-worker` is a standard Go Temporal Worker (`cmd/gcp-worker/main.go`) with no HTTP server. When `CLOUD_RUN_WORKER_POOL` or `K_REVISION` is set, it registers `go.temporal.io/sdk/contrib/gcp/cloudrun/id.NewCloudRunIDPlugin()` so each Cloud Run instance reports `<instance-id>@<revision>` in Temporal Cloud, and reads `TEMPORAL_DEPLOYMENT_NAME` and `TEMPORAL_WORKER_BUILD_ID` for Worker Versioning.

## 1. Build and push the image

```sh
PROJECT_ID=your-gcp-project
REGION=us-central1
IMAGE="${REGION}-docker.pkg.dev/${PROJECT_ID}/temporal-demos/gcp-worker:v1"

docker build -f docker/gcp-worker.Dockerfile -t "${IMAGE}" .
docker push "${IMAGE}"
```

## 2. Create the Cloud Run Worker Pool

Set `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` (from GCP Secret Manager), `TEMPORAL_TLS=true`, `TEMPORAL_GCP_TASK_QUEUE=agent-across-clouds-gcp`, `TEMPORAL_DEPLOYMENT_NAME`, and `TEMPORAL_WORKER_BUILD_ID` to match the Temporal Cloud Worker Deployment:

```sh
gcloud beta run worker-pools deploy agent-across-clouds-gcp \
  --project="${PROJECT_ID}" \
  --region="${REGION}" \
  --image="${IMAGE}" \
  --set-env-vars="TEMPORAL_ADDRESS=<namespace>.tmprl.cloud:7233,TEMPORAL_NAMESPACE=<namespace>,TEMPORAL_TLS=true,TEMPORAL_GCP_TASK_QUEUE=agent-across-clouds-gcp,TEMPORAL_DEPLOYMENT_NAME=agent-across-clouds-gcp,TEMPORAL_WORKER_BUILD_ID=v1,CLOUD_RUN_REGION=${REGION}" \
  --set-secrets="TEMPORAL_API_KEY=temporal-api-key:latest"
```

Temporal Cloud scales the Worker Pool between zero and active instances via the Cloud Run Admin API once you register the Worker Deployment Version in Temporal Cloud with the GCP Cloud Run compute provider and invoker service account.

## 3. Point `web` at the GCP Task Queue

Set `TEMPORAL_GCP_TASK_QUEUE=agent-across-clouds-gcp` on `web` if it differs from `<TEMPORAL_TASK_QUEUE>-gcp`.
