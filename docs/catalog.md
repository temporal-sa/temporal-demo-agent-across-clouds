# Catalog readiness

Design contract for onboarding `agent-across-clouds` to `tmprl-demo.cloud` (`temporal-sa/temporal-fieldkit-platform`). The catalog's Add a Demo flow drafts the `DemoProject` resource from this repository; no `DemoProject` YAML is committed here.

1. **Session boundary and identity source.**
   Each browser receives an HMAC-SHA256 signed `HttpOnly` cookie (`aac_session`, `SameSite=Lax`, `Secure` when served over HTTPS) containing an opaque random session ID. When `TRUST_PROXY_AUTH_HEADERS=true` behind the catalog SSO ingress, `web` hashes `X-Temporal-Auth-Subject` into the session key instead, falling back to the signed cookie if the header is absent. Client-supplied query/body session IDs are never trusted.

2. **What the session identity scopes.**
   Every **Release Inquiry** Workflow ID (`inquiry-<queue-scope>-<session>-<run-id>`), the per-session fault control Workflow ID (`faults-<queue-scope>-<session>`), API reads, SSE streams, **Release Approval** Updates, outage toggles, and session resets are strictly scoped to the caller's session. Resetting a session terminates only that session's fault control Workflow and clears its active view without affecting other concurrent viewers.

3. **Task-queue environment variable, base queue, and how Workflow code inherits the queue.**
   `TEMPORAL_TASK_QUEUE` is the single base Task Queue (default `agent-across-clouds`), read by `web` and `aws-worker`. `gcp-worker` polls `TEMPORAL_GCP_TASK_QUEUE` when set, otherwise `<TEMPORAL_TASK_QUEUE>-gcp`. `web` passes `GCPTaskQueue` in `ReleaseInquiryInput`; inside `ReleaseInquiryWorkflow`, if `GCPTaskQueue` is empty it deterministically derives `workflow.GetInfo(ctx).TaskQueueName + "-gcp"`. Queue names are never hardcoded or read from env inside Workflow code.

4. **How Workflow IDs and external records stay distinct across workspaces that share a Namespace.**
   `<queue-scope>` is a short SHA-256 prefix of `TEMPORAL_TASK_QUEUE`, so workspaces sharing a Temporal Namespace with different injected task queues never collide on Workflow IDs or list each other's executions. The demo has no shared external database; all state lives in Temporal.

5. **Build and component mapping.**
   - `web` (`docker/web.Dockerfile`, Kubernetes Deployment on EKS): Go stdlib HTTP API + built Svelte SPA served from `/srv/web` via `os.DirFS` (deliberate waiver of the separate-nginx-component baseline, noted in `README.md`).
   - `aws-worker` (`docker/aws-worker.Dockerfile`, `serverless.provider: aws-agentcore`, `linux/arm64`): Go `go.temporal.io/googleadk` Worker running `ReleaseInquiryWorkflow`, `SessionFaultsWorkflow`, Gemini `InvokeModel`, and AWS Activities, plus AgentCore's `:8080` `/ping` and `/invocations` HTTP endpoints. Reads `TEMPORAL_DEPLOYMENT_NAME` and `TEMPORAL_WORKER_BUILD_ID` for Worker Versioning.
   - `gcp-worker` (`docker/gcp-worker.Dockerfile`, GCP Cloud Run Worker Pool): Pure Go Temporal Serverless Worker running GCP Activities with Worker Versioning (`TEMPORAL_DEPLOYMENT_NAME`, `TEMPORAL_WORKER_BUILD_ID`) and `go.temporal.io/sdk/contrib/gcp/cloudrun/id` when running on Cloud Run.

6. **Public and internal routes.**
   Single public ingress hostname routed to `web` port `8080`:
   - `GET /` and client SPA routes → Svelte static assets from `/srv/web`
   - `GET /healthz` → smoke-check endpoint
   - `GET /api/state` → initial view payload (presets, inquiries, outage toggles, Temporal UI link config)
   - `GET /api/events` → SSE stream of session inquiry states and outage toggles
   - `POST /api/inquiries` → start a **Release Inquiry** Workflow (returns created inquiry view immediately)
   - `POST /api/inquiries/{id}/approval` → deliver **Release Approval** via Temporal Update (returns updated inquiry view)
   - `POST /api/faults` → toggle AWS Rights or GCP Audience downstream service outage via Signal-With-Start
   - `POST /api/reset` → clear session outages and active session list
   - `POST /codec/{decode,encode,download}` → optional Temporal Codec Server (active when encryption or S3 external storage is enabled; enforces Temporal Cloud JWTs via JWKS and `X-Namespace` authorization)

7. **Temporal configuration and credential flow.**
   Every process loads Temporal client options with `envconfig.LoadClientOptions(envconfig.LoadClientOptionsRequest{DisableFile: true})`, reading `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY`, and `TEMPORAL_TLS*` (or mTLS cert files via standard envconfig). `web` receives `TEMPORAL_UI_URL` to construct Temporal UI deep links without hardcoding namespaces.

8. **Required secrets and external state.**
   - `GEMINI_API_KEY` (and optional `GOOGLE_GEMINI_BASE_URL` when routed through the catalog `spec.llm.gateway: litellm`) — granted only to `aws-worker`.
   - `SESSION_SECRET` — optional generated secret for `web` cookie signing (falls back to random per-process key locally).
   - `PAYLOAD_ENCRYPTION_SEED` — optional shared 64-byte ML-KEM-768 seed enabling post-quantum payload encryption across `web`, `aws-worker`, and `gcp-worker`, plus the JWT-enforcing `/codec` server on `web`.
   - `EXTERNAL_STORAGE_S3_BUCKET` — optional S3 bucket (provisionable via `spec.aws` on `web` and `aws-worker` only; `gcp-worker` stays AWS-free) for claim-check offloading of oversized LLM payloads.
   - No external database or Redis required.

9. **The smoke-check endpoint.**
   `GET /healthz` on `web:8080` returns `200 OK` JSON (`{"status":"ok","task_queue":"..."}`) after verifying the static web directory and Temporal client initialization without mutating state or calling LLMs.

10. **Known mismatches with what the catalog supports today.**
    - **GCP Cloud Run Worker Pools** are not yet a `DemoProject` component runtime in `temporal-fieldkit-platform`. Until Cloud Run support lands in the catalog, `gcp-worker` is deployed manually to GCP Cloud Run (see `deploy/cloudrun/README.md`) targeting the project's Temporal Cloud namespace, and `TEMPORAL_GCP_TASK_QUEUE` is configured on `web` to point at its queue.
    - **`aws-agentcore`** is a pre-release Temporal Cloud compute provider that must be enabled on the project's Temporal Cloud namespace.
    - Because `aws-worker` is a serverless component (`aws-agentcore`), catalog **crashable workspaces** are disabled by platform design.
