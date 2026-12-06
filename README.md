# Agent across clouds

A streaming release-operations agent built with Google ADK and Temporal that calls tools inside AWS and GCP, survives cloud service outages mid-run, and pauses for human Release Approval inside one durable Workflow.

## The scenario

Before a streaming platform launches a film or series (**Title**) in a country (**Territory** such as `US`, `UK`, `DE`, `JP`, or `BR`), release operations runs a launch-readiness review across systems that sit in different clouds:

1. Check content supply-chain and legal clearance in **AWS**. Release ops verifies whether localized 4K masters, dubs, and subtitles (**Master Assets**) have passed QC and whether the platform holds streaming rights (**Rights Clearance**) on the target date or faces a theatrical exclusivity holdback.
2. Forecast viewer demand in **GCP**. Release ops checks pre-launch watchlist additions and trailer completion (**Audience Demand**) alongside opening-week benchmarks for similar titles in that genre and territory (**Comparable Performance**) to prioritize launches.
3. Require human sign-off before committing the launch in **AWS**. An AI agent proposes a **Release Schedule** covering only cleared, QC-passed territories, then pauses for an operator's **Release Approval** before writing the schedule.

![Release Operations web UI showing an agent workflow paused for Release Approval after completing AWS Bedrock AgentCore reasoning and GCP Cloud Run audience benchmark steps](docs/images/release-ops-ui.png)

## The problem

Enterprise AI agents often need private data in more than one cloud, just like the AWS content/rights and GCP analytics split above. Without Temporal, letting one agent call tools in both clouds forces teams to expose private APIs across clouds, wire VPNs or cross-cloud gateways, and build custom checkpoint tables so downstream outages or human approval waits do not wipe out the agent's in-flight reasoning.

## What's in it

- **Cross-cloud tool locality in one Workflow:** AWS and GCP Workers poll outward on separate Task Queues via [Google ADK `ActivityAsTool`](https://docs.temporal.io/develop/go/integrations/google-adk) and [Worker-Specific Task Queues](https://docs.temporal.io/design-patterns/worker-specific-taskqueue). See [RUNBOOK.md](RUNBOOK.md#one-agent-workflow-runs-aws-and-gcp-tools-inside-their-own-clouds).
- **Mid-run cloud outage recovery:** A failing AWS or GCP tool retries on its own Task Queue under a [Temporal Retry Policy](https://docs.temporal.io/encyclopedia/retry-policies) without losing prior agent turns or re-running tools from the other cloud. See [RUNBOOK.md](RUNBOOK.md#a-downstream-cloud-outage-pauses-only-the-affected-tool).
- **Long-running serverless agent with human Release Approval:** Native ADK tool confirmation paired with a [Temporal Update](https://docs.temporal.io/develop/go/message-passing#updates) parks the agent at zero serverless compute until an operator approves or rejects the Release Schedule. See [RUNBOOK.md](RUNBOOK.md#the-agent-waits-durably-on-agentcore-for-release-approval).

## How it works

```mermaid
%%{init: {"theme": "base", "flowchart": {"nodeSpacing": 40, "rankSpacing": 60, "padding": 18}, "themeVariables": {
  "fontSize": "15px",
  "primaryColor": "#141414",
  "primaryTextColor": "#f8fafc",
  "primaryBorderColor": "#444ce7",
  "lineColor": "#1ff1a5",
  "textColor": "#f8fafc",
  "clusterBkg": "#1a1830",
  "clusterBorder": "#465a78",
  "titleColor": "#cacbf9",
  "edgeLabelBackground": "#141414"
}}}%%
flowchart TB
  subgraph card[" "]
    direction TB
    ui["Release Operations UI + Go API<br/>EKS · SSE + Describe Memo"]
    temporal[("Temporal Cloud<br/>agent-across-clouds · agent-across-clouds-gcp")]

    subgraph aws["AWS · BEDROCK AGENTCORE"]
      awsWorker["aws-worker (Go + Google ADK)<br/>ReleaseInquiryWorkflow · Gemini<br/>Content & Rights Activities"]
    end

    subgraph gcp["GCP · CLOUD RUN WORKER POOL"]
      gcpWorker["gcp-worker (Go)<br/>Audience Demand & Comps Activities"]
    end
  end

  ui -- "Start Workflow / Approval Update / Describe" --> temporal
  awsWorker -- "poll default queue" --> temporal
  gcpWorker -- "poll -gcp queue" --> temporal

  classDef card fill:#141414,stroke:#141414,color:#141414
  classDef temporal fill:#141414,stroke:#444ce7,stroke-width:2px,color:#f8fafc
  classDef pods fill:#141414,stroke:#4fd8ff,stroke-width:2px,color:#f8fafc
  classDef controller fill:#141414,stroke:#b664ff,stroke-width:2px,color:#f8fafc
  classDef env fill:#141414,stroke:#1ff1a5,stroke-width:1px,stroke-dasharray:4 3,color:#1ff1a5
  class card card
  class temporal temporal
  class ui pods
  class awsWorker controller
  class gcpWorker pods
  class aws,gcp env
```

| Component | Runtime (hosted) | Role |
|---|---|---|
| `web` | EKS (`docker/web.Dockerfile`) | Go HTTP API, SSE state stream via zero-Action Describe, Svelte SPA served from disk |
| `aws-worker` | AWS Bedrock AgentCore (`docker/aws-worker.Dockerfile`) | Google ADK ReACT Workflow, Gemini model calls, AWS Content & Rights tools |
| `gcp-worker` | GCP Cloud Run Worker Pool (`docker/gcp-worker.Dockerfile`) | GCP Audience Demand & Comparable Performance tools |

### Execution sequence

```mermaid
%%{init: {"theme": "base", "sequence": {"mirrorActors": false, "boxMargin": 8, "noteMargin": 12, "messageMargin": 38}, "themeVariables": {
  "fontSize": "15px",
  "textColor": "#1ff1a5",
  "background": "#141414",
  "actorBkg": "#141414",
  "actorBorder": "#444ce7",
  "actorTextColor": "#f8fafc",
  "actorLineColor": "#465a78",
  "signalColor": "#1ff1a5",
  "signalTextColor": "#f8fafc",
  "labelBoxBkgColor": "#1a1830",
  "labelBoxBorderColor": "#7f86f1",
  "labelTextColor": "#cacbf9",
  "loopTextColor": "#cacbf9",
  "noteBkgColor": "#1a1830",
  "noteBorderColor": "#7f86f1",
  "noteTextColor": "#f8fafc",
  "activationBkgColor": "#1a1830",
  "activationBorderColor": "#1ff1a5"
}}}%%
sequenceDiagram
  rect rgb(20, 20, 20)
  participant op as Operator UI
  participant web as Go API (EKS)
  participant t as Temporal Cloud
  box rgb(26, 24, 48) AWS · BEDROCK AGENTCORE
  participant aws as aws-worker
  end
  box rgb(26, 24, 48) GCP · CLOUD RUN WORKER POOL
  participant gcp as gcp-worker
  end

  op->>web: ① Submit Release Inquiry
  web->>t: Start ReleaseInquiryWorkflow
  aws->>t: ② Poll default queue, start ADK ReACT loop
  aws->>t: InvokeModel (Gemini) + record reasoning in Memo
  web-->>op: Live SSE state (zero-Action Describe)
  aws->>t: ③ Schedule AWS Content & Rights Activities
  aws->>aws: Run aws_get_title_assets & aws_check_territory_rights
  aws->>t: ④ Schedule GCP Activities on -gcp queue
  gcp->>t: Poll -gcp queue, run Audience Demand & Comps
  gcp-->>t: Return results (retries durably on 503 outage)
  aws->>t: ⑤ Propose Release Schedule (ADK RequestConfirmation)
  Note over t: Waits up to 24h for Release Approval (zero serverless compute)
  op->>web: ⑥ Approve Release
  web->>t: UpdateWorkflow (approve_release)
  aws->>t: ⑦ Wake AgentCore, replay history, run aws_schedule_territory_release
  aws-->>t: Complete Workflow with Release Brief
  web-->>op: Render Release Brief & Schedule ID
  end
```

## Run it

Prerequisites: Docker, Docker Compose, and `make`.

```sh
make demo            # standard local stack
make demo-encrypted  # auto-generates an ML-KEM-768 key, encrypts all payloads, and enables /codec
```

Open `http://localhost:8080` for the Release Operations UI and `http://localhost:8233` for Temporal UI. Without `GEMINI_API_KEY`, `aws-worker` runs a built-in deterministic offline model that exercises the real ADK Workflow, cross-cloud Activities, outage retries, and human approval loop. Set `GEMINI_API_KEY` in `.env` (see `.env.example`) to run live Gemini calls (`gemini-4-hydrogen` by default).

Optional security and large-payload features (all env-configured in `.env.example`):
- Post-quantum payload encryption (`PAYLOAD_ENCRYPTION_SEED` / `PAYLOAD_ENCRYPTION_SEED_FILE`) encrypts Workflow, Activity, Memo, and Failure (`EncodeCommonAttributes`) payloads client-side with NIST FIPS 203 ML-KEM-768 and AES-256-GCM across `web`, `aws-worker`, and `gcp-worker`.
- S3 External Storage claim-check (`EXTERNAL_STORAGE_S3_BUCKET`) offloads oversized encrypted payloads (such as large LLM conversation histories) on `aws-worker` and `web` using `go.temporal.io/sdk/contrib/aws/s3driver`, while `gcp-worker` requires zero AWS credentials.
- When either option is enabled, `web` exposes a Temporal Codec Server at `/codec` (`converter.NewPayloadHTTPHandler`) that enforces Temporal Cloud JWT verification (`https://login.tmprl.cloud/.well-known/jwks.json`) and `X-Namespace` authorization.

Resetting, running tests, and deploying `gcp-worker` to Cloud Run: [RUNBOOK.md](RUNBOOK.md) and [deploy/cloudrun/README.md](deploy/cloudrun/README.md).

## Notes

- **Single Go `web` component:** By owner choice, `web` serves both `/api/*` and the built Svelte SPA from `/srv/web` via `os.DirFS` (not embedded in the binary), waiving the separate-nginx-component baseline.
- **Starfield animation:** By owner choice, the animated starfield omits `prefers-reduced-motion` overrides and pause controls; all foreground panels use opaque backgrounds.
- **Fonts:** `web/public/fonts/` bundles Manrope and Noto Sans Mono under the SIL Open Font License (see the `OFL-*.txt` files beside them).
- **Domain glossary and ADR:** See [GLOSSARY.md](GLOSSARY.md) and [docs/adr/0001-two-cloud-worker-topology.md](docs/adr/0001-two-cloud-worker-topology.md).
