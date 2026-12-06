<script>
  import { renderMarkdown } from "../lib/markdown.js";
  let { step, thinking = "" } = $props();

  function cloudLabel(step) {
    if (step.cloud === "gcp") {
      return "GCP · Cloud Run";
    }
    return "AWS · AgentCore";
  }

  function statusClass(status) {
    if (status === "running") return "running";
    if (status === "retrying") return "retrying";
    if (status === "awaiting_approval") return "awaiting_approval";
    if (status === "rejected" || status === "failed") return "failed";
    return "completed";
  }

  function statusLabel(step) {
    if (step.status === "awaiting_approval") return "awaiting approval";
    if (step.status === "retrying") {
      return step.retry_attempt ? `retrying · attempt ${step.retry_attempt}` : "retrying";
    }
    return step.status;
  }
</script>

<article class="step-card {step.kind === 'llm' ? 'step-llm' : `cloud-${step.cloud || 'aws'}`}">
  <div class="step-head">
    <div class="step-title-group">
      <span class="cloud-badge {step.cloud || 'aws'}">{cloudLabel(step)}</span>
      {#if step.kind === "llm"}
        <span class="llm-badge">LLM · {step.tool_name}</span>
      {/if}
      <span class="step-name">{step.label}</span>
    </div>
    <span class="status-pill {statusClass(step.status)}">
      {statusLabel(step)}
    </span>
  </div>

  {#if step.summary}
    <div class="step-summary">{step.summary}</div>
  {/if}

  {#if step.retry_error}
    <div class="retry-detail">{step.retry_error}</div>
  {/if}

  {#if step.kind === "llm" && thinking}
    <div class="thinking-box" class:streaming={step.status === "running"}>
      <div class="thinking-label">
        {step.status === "running" ? "Live Thinking" : "Model Thinking"}
      </div>
      <div class="thinking-text markdown-body">{@html renderMarkdown(thinking)}</div>
    </div>
  {/if}

  <div class="step-locality">
    {#if step.task_queue}
      <span class="meta-chip">queue: {step.task_queue}</span>
    {/if}
    {#if step.runtime}
      <span class="meta-chip">runtime: {step.runtime}</span>
    {/if}
    {#if step.region}
      <span class="meta-chip">region: {step.region}</span>
    {/if}
    {#if step.worker_id}
      <span class="meta-chip">worker: {step.worker_id}</span>
    {/if}
  </div>
</article>
