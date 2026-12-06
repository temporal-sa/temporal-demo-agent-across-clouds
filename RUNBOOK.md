# Runbook: Agent across clouds

## What it shows

This demo shows a media release-operations agent that evaluates a Title across AWS and GCP before scheduling a launch, in which cross-cloud tool locality, a mid-run cloud service outage, and a human release sign-off pause happen, and a viewer can see each problem and how Temporal resolves it without being told.

- [One agent Workflow runs AWS and GCP tools inside their own clouds](#one-agent-workflow-runs-aws-and-gcp-tools-inside-their-own-clouds)
- [A downstream cloud outage pauses only the affected tool](#a-downstream-cloud-outage-pauses-only-the-affected-tool)
- [The agent waits durably on AgentCore for Release Approval](#the-agent-waits-durably-on-agentcore-for-release-approval)

## Open the demo

Open the hosted deployment from the demo catalog (or `http://localhost:8080` locally). Sign in when prompted on the hosted deployment. Each browser session is isolated by cookie or SSO subject, so your inquiries, approval decisions, and downstream outage toggles stay private to your session.

A healthy start shows **AWS Rights: Online**, **GCP Audience: Online**, three preset Release Inquiries on the left, and a **Worker Deployments** link in the top bar.

## One agent Workflow runs AWS and GCP tools inside their own clouds

### The problem

A streaming release operations team needs to check Title catalog assets and Rights Clearance locked in AWS alongside Audience Demand and Comparable Performance locked in GCP before scheduling a launch. Calling across clouds directly forces teams to expose internal APIs over the public internet, stand up cross-cloud VPNs or peering, or split one agent into separate per-cloud orchestrators with custom handoff state.

### How Temporal handles it

The Google ADK ReACT loop runs inside a single Temporal Workflow (`ReleaseInquiryWorkflow`) on `aws-worker` (Amazon Bedrock AgentCore). AWS tools inherit the default Task Queue (`agent-across-clouds`), while GCP tools target `agent-across-clouds-gcp` via [`googleadk.ActivityAsTool`](https://docs.temporal.io/develop/go/integrations/google-adk) and [Worker-Specific Task Queues](https://docs.temporal.io/design-patterns/worker-specific-taskqueue). Both Workers make outbound long-poll connections to Temporal Cloud, so neither cloud exposes private data APIs to the other.

### See it

1. Confirm both **AWS Rights: Online** and **GCP Audience: Online** are green in the top bar.
2. Click **Starfall Protocol · DE & JP launch** under **Release Inquiries**.
3. Watch the **Execution Trace** cards appear. Content and Rights calls carry **AWS · AgentCore** badges and the base queue; Audience Demand and Comparable Performance calls carry **GCP · Cloud Run** badges, the `-gcp` queue, and Cloud Run region/worker metadata.
4. Click **Open in Temporal UI** to inspect the single Event History showing both Task Queues, then click **Worker Deployments** to show the AWS AgentCore and GCP Cloud Run serverless Worker Deployments.

### The code

[`internal/agent/workflow.go` lines 189–231](https://github.com/temporal-sa/temporal-demo-agent-across-clouds/blob/1167b08fb0e93bf8a0e64464616b6784f7bbd49a/internal/agent/workflow.go#L189-L231) (`code -g internal/agent/workflow.go:189`)

```go
awsOpts := workflow.ActivityOptions{
	StartToCloseTimeout: 30 * time.Second,
	RetryPolicy:         toolRetry,
}
gcpOpts := workflow.ActivityOptions{
	TaskQueue:           gcpQueue,
	StartToCloseTimeout: 30 * time.Second,
	RetryPolicy:         toolRetry,
}

checkRights, err := googleadk.ActivityAsTool(awsActs.CheckTerritoryRights, googleadk.ActivityToolOptions{
	Name:            awstools.ActivityCheckTerritoryRights,
	Description:     "Check Rights Clearance and exclusivity holdbacks for a Title in a Territory from AWS.",
	ActivityOptions: awsOpts,
})
getDemand, err := googleadk.ActivityAsTool(gcpActs.GetAudienceDemand, googleadk.ActivityToolOptions{
	Name:            gcptools.ActivityGetAudienceDemand,
	Description:     "Query viewer Audience Demand signals and opening-week projections for a Title in a Territory from GCP.",
	ActivityOptions: gcpOpts,
})
```

- `awsOpts` omits `TaskQueue` so AWS tools inherit `ReleaseInquiryWorkflow`'s queue (`agent-across-clouds`).
- `gcpOpts.TaskQueue` routes GCP tools to `gcpQueue` (`agent-across-clouds-gcp`), passed in Workflow input or derived deterministically from `workflow.GetInfo(ctx).TaskQueueName + "-gcp"`.
- Cross-queue Activity dispatch uses Temporal Worker Deployment routing so the pinned AgentCore Workflow dispatches to the Cloud Run Worker Deployment's current version.

Docs: [Google ADK Go Integration](https://docs.temporal.io/develop/go/integrations/google-adk), [Worker-Specific Task Queues](https://docs.temporal.io/design-patterns/worker-specific-taskqueue)

### Where else this shows up

Financial or healthcare agents that query on-premises ledgers or VPC-private databases alongside cloud-hosted ML analytics without opening inbound firewall rules.

## A downstream cloud outage pauses only the affected tool

### The problem

Halfway through an agent run, after AWS tools have already completed, a downstream analytics service in GCP returns 503 errors or rate limits. A standard agent loop either crashes and discards the entire conversation or forces the operator to restart from scratch and re-run completed tools in AWS.

### How Temporal handles it

Each tool call runs as an independent Temporal Activity backed by a [Retry Policy](https://docs.temporal.io/encyclopedia/retry-policies). When the GCP Audience service fails, Temporal retries only that GCP Activity with exponential backoff while preserving the Workflow's completed AWS results and ADK session state in Event History. The UI reads live retry attempts from `DescribeWorkflowExecution.PendingActivities` at zero billable Actions.

### See it

1. Click **GCP Audience: Online** in the top bar so it turns red (**GCP Audience: Offline**).
2. Click **Starfall Protocol · DE & JP launch**.
3. Watch the AWS tools (`Get Title Assets`, `Check Territory Rights`) complete first, then an amber retry card appears for `gcp_get_audience_demand` showing live attempt counts and `503 Service Unavailable`.
4. Open **Open in Temporal UI** to see the pending GCP Activity retrying while the AWS Activity completions remain recorded in history.
5. Click **GCP Audience: Offline** to restore the service. The retrying Activity succeeds on its next attempt and the agent moves directly to the Release Approval step without re-running AWS tools.

### The code

[`internal/agent/workflow.go` lines 183–188](https://github.com/temporal-sa/temporal-demo-agent-across-clouds/blob/1167b08fb0e93bf8a0e64464616b6784f7bbd49a/internal/agent/workflow.go#L183-L188) (`code -g internal/agent/workflow.go:183`)

```go
toolRetry := &temporal.RetryPolicy{
	InitialInterval:    2 * time.Second,
	BackoffCoefficient: 1.5,
	MaximumInterval:    10 * time.Second,
	MaximumAttempts:    30,
}
```

- `InitialInterval: 2s` and `MaximumInterval: 10s` keep recovery prompt during a live outage while avoiding tight retry loops.
- `MaximumAttempts: 30` bounds Temporal Cloud retry Actions if a toggle is left offline.
- Fault simulation lives outside `ReleaseInquiryWorkflow`, inside `internal/faults/check.go` called by the Activities, using a per-session control Workflow Memo that auto-expires after 5 minutes. Production code omits `faults.CheckServiceOutage`.

Docs: [Temporal Retry Policies](https://docs.temporal.io/encyclopedia/retry-policies), [Error Handling Patterns](https://docs.temporal.io/design-patterns/error-handling-patterns)

## The agent waits durably on AgentCore for Release Approval

### The problem

Before committing a Release Schedule, an operator must review the agent's cross-cloud findings and sign off. Human review takes minutes or hours, longer than a serverless microVM session (such as Amazon Bedrock AgentCore's idle session timeout). Teams normally have to build external session databases and custom resume handlers so the agent remembers its full tool context when the human clicks approve.

### How Temporal handles it

`aws_schedule_territory_release` is wrapped with Google ADK's native `tool.WithConfirmation`. When the model proposes a Release Schedule, `runner.Run` pauses cleanly, `googleadk.PendingConfirmations` surfaces the proposed call, and the Workflow blocks on `workflow.AwaitWithTimeout` (24 hours) awaiting a [Temporal Update](https://docs.temporal.io/develop/go/message-passing#updates). No Worker compute runs while waiting. When the operator approves or rejects, Temporal wakes `aws-worker`, replays the ADK session from Event History, and resumes `runner.Run` with `googleadk.ConfirmationResponse`.

### See it

1. After the cross-cloud checks finish on **Starfall Protocol · DE & JP launch**, the **Release Approval Required** card appears proposing `DE` (holding `JP` because of its exclusivity holdback).
2. Notice the Workflow status is **Awaiting Release Approval**. Open **Open in Temporal UI** to confirm no Activities or Worker tasks are running while paused.
3. Enter an optional note and click **Approve Release** (or **Reject & Hold** to see the agent decline to schedule).
4. On approval, `Schedule Territory Release` executes on AWS, returns a `REL-…` schedule ID, and the agent writes the final **Release Brief**.

### The code

[`internal/agent/workflow.go` lines 144–173](https://github.com/temporal-sa/temporal-demo-agent-across-clouds/blob/1167b08fb0e93bf8a0e64464616b6784f7bbd49a/internal/agent/workflow.go#L144-L173) and [lines 245–249](https://github.com/temporal-sa/temporal-demo-agent-across-clouds/blob/1167b08fb0e93bf8a0e64464616b6784f7bbd49a/internal/agent/workflow.go#L245-L249) (`code -g internal/agent/workflow.go:144`)

```go
approvalToolset := tool.WithConfirmation(
	staticToolset{name: "aws-release-actions", tools: []tool.Tool{scheduleRelease}},
	true,
	nil,
)
// ...
state.PendingApproval = buildPendingApproval(pending[0])
state.Status = domain.StatusAwaitingApproval
_ = upsertInquiryMemo(ctx, state)

approved, err := workflow.AwaitWithTimeout(ctx, approvalTimeout, func() bool {
	return decision != nil
})
// ...
nextMsg = googleadk.ConfirmationResponse(googleadk.ConfirmationDecision{
	FunctionCallID: pending[0].FunctionCallID,
	Confirmed:      decision.Approved,
})
```

- `tool.WithConfirmation` guarantees `aws_schedule_territory_release` never executes until confirmed.
- `approvalTimeout` (24 hours) ensures abandoned approvals close cleanly instead of holding active storage indefinitely.
- The Update validator ([`internal/agent/workflow.go` lines 94–102](https://github.com/temporal-sa/temporal-demo-agent-across-clouds/blob/1167b08fb0e93bf8a0e64464616b6784f7bbd49a/internal/agent/workflow.go#L94-L102)) rejects duplicate or stale approvals with `409 Conflict` before mutating state.

Docs: [Temporal Updates](https://docs.temporal.io/develop/go/message-passing#updates), [Approval Pattern](https://docs.temporal.io/design-patterns/approval)

## Reset and tear down

Click **Reset** in the top bar. It clears your session's downstream outage toggles, terminates any still-running inquiries for your session so retries stop immediately, and clears the session view without affecting other viewers.

## When something goes wrong

| Symptom | Likely cause | Fix |
|---|---|---|
| GCP steps stay in `Running` without retrying | `gcp-worker` is not running or polls a different Task Queue | Verify `TEMPORAL_GCP_TASK_QUEUE` matches between `web` and `gcp-worker` |
| Inquiry fails on first model turn | `GEMINI_API_KEY` is invalid or quota-limited | Check `GEMINI_API_KEY` / `GOOGLE_GEMINI_BASE_URL`, or set `DEMO_STUB_LLM=true` locally |
| Approval returns `409 Conflict` | Another tab already answered that approval or the inquiry completed | Reload the inquiry trace; no duplicate schedule was created |

## Run it locally

Prerequisites: Docker, Docker Compose, and `make`. All variables are documented in `.env.example`.

```sh
make demo      # build images and start Temporal dev server, aws-worker, gcp-worker, and web
make test      # run Go tests with -race inside a container
make reset     # tear down volumes and restart cleanly
make down      # stop and remove containers
```

Local URLs:
- Release Operations UI: `http://localhost:8080`
- Temporal UI: `http://localhost:8233`

To run against live Gemini locally, copy `.env.example` to `.env`, set `GEMINI_API_KEY`, and run `make demo`. Leave `GEMINI_API_KEY` empty (or set `DEMO_STUB_LLM=true`) to run with the built-in deterministic offline model.
