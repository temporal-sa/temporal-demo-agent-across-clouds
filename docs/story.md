# The story

## The sentence

This demo shows a media release-operations agent that evaluates a Title across AWS and GCP before scheduling a launch, in which cross-cloud tool locality, a mid-run cloud service outage, and a human release sign-off pause happen, and a viewer can see each problem and how Temporal resolves it without being told.

## The use case

A streaming release operations team asks a **Release Agent** whether a **Title** is ready to launch in specific **Territories** and asks it to schedule the launch. Content and licensing data (**Master Assets**, **Rights Clearance**, and **Release Schedules**) are locked inside AWS, while viewer engagement data (**Audience Demand** and **Comparable Performance**) is locked inside GCP. One Google ADK ReACT agent investigates across both clouds, survives downstream cloud outages without losing reasoning, and pauses for operator **Release Approval** before committing the **Release Schedule**.

## The problems

| Problem | Appears when | Resolved when | Proof |
|---|---|---|---|
| **Cross-cloud tool locality without network plumbing.** Tools must run inside AWS and GCP to reach cloud-private resources, forcing teams to build cross-cloud VPNs, public API gateways, or split orchestrators. | A **Release Inquiry** runs and invokes AWS Content & Rights tools (`AWS · AgentCore`) alongside GCP Audience & Demand tools (`GCP · Cloud Run`) in the same ReACT trace. | Every tool runs strictly inside its cloud via outbound-polling cloud Task Queues inside one unified Temporal Workflow. | Open the Workflow link in Temporal UI: one Event History shows `ActivityTaskScheduled` targeting both the AWS base queue and the `<base>-gcp` queue, and Worker Deployments lists both serverless pools. |
| **Downstream cloud service outage mid-run.** When a cloud-local API fails or throttles halfway through an agent run, naive agent loops crash and discard prior reasoning or re-run completed tools from the other cloud. | The presenter toggles **GCP Audience** (or **AWS Rights**) offline before or during a **Release Inquiry**; the affected step card shows live retry attempts and backoff (`503 Service Unavailable`). | Toggling the service back online lets the single failed Activity succeed on its next retry and continue the exact ReACT loop without re-executing earlier steps. | Temporal UI Event History shows the Activity's retry attempt count (`ActivityTaskStarted.attempt > 1`) while earlier AWS/GCP tool completions remain untouched. |
| **Long-running serverless agent pauses for human approval.** Waiting minutes or hours for human sign-off expires serverless agent sessions (such as Bedrock AgentCore microVMs) unless teams build explicit external checkpoint databases. | After analyzing both clouds, the **Release Agent** proposes a **Release Schedule** and pauses in `Awaiting Release Approval` via ADK `RequestConfirmation`. | Clicking **Approve Release** (or **Reject**) sends a Temporal Update; Temporal wakes the serverless worker, replays Workflow history, and completes the **Release Brief** with zero explicit state code. | Temporal UI shows the Workflow sleeping cleanly at zero compute during the pause, the Update event carrying `ConfirmationDecision`, and the subsequent `ScheduleTerritoryRelease` Activity on approval. |

## Sources

- Model pricing estimates cited during design (`gemini-4-hydrogen` at $1.50/$7.50 per 1M tokens; `gemini-4-neon` at $3.00/$15.00 per 1M tokens) came from Google AI Studio pricing as of December 2026. No cost claims appear on screen.
