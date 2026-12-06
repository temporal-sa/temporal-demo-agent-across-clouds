# Two-cloud Worker topology with AgentCore and Cloud Run

We split the demo into three components: a single Go `web` component (HTTP API plus Svelte SPA served from disk) on EKS, a Go `aws-worker` running both the Google ADK ReACT Workflow and AWS-local Activities on Amazon Bedrock AgentCore Runtime, and a Go `gcp-worker` running GCP-local Activities as a Temporal Serverless Worker on a GCP Cloud Run Worker Pool (deployed manually until the demo catalog supports Cloud Run). Cross-cloud tool calls route via `googleadk.ActivityAsTool` with a separate GCP Task Queue and `VersioningIntentDefault` so the versioned AgentCore Workflow dispatches cleanly to the GCP Cloud Run Worker Deployment's current version.

Running both cloud workers as Temporal Serverless Workers proves two things in one deployment: Temporal Cloud manages scale-to-zero Serverless Worker Deployments across AWS (AgentCore) and GCP (Cloud Run Worker Pools) in one unified Worker Deployments view, and long-running agents—including human-in-the-loop pauses and downstream outages—survive serverless idle shutdowns without explicit external state management.

## Considered Options

- **Three workers (EKS agent loop + AWS Lambda/AgentCore tools + GCP Cloud Run tools):** Gives symmetrical separation between a neutral agent worker and both clouds, but adds an extra component and image without adding a distinct proof point over running the agent loop directly on AgentCore.
- **Two EKS/Cloud Run workers (no serverless AWS component):** Preserves catalog crashable workspaces, but loses the Temporal Serverless Worker Deployment view in Temporal Cloud and the AgentCore long-running state durability story.

## Consequences

- Using `aws-agentcore` requires the pre-release `aws-agentcore` compute provider to be enabled on the target Temporal Cloud namespace and requires `linux/arm64` images listening on `0.0.0.0:8080` (`/ping`, `/invocations`).
- Catalog crashable workspaces are disabled whenever a project includes a serverless component; live failure demos therefore target downstream cloud services rather than killing worker pods.
