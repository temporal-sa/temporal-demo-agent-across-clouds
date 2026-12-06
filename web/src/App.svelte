<script>
  import { onMount } from "svelte";
  import Starfield from "./components/Starfield.svelte";
  import StepCard from "./components/StepCard.svelte";
  import ApprovalCard from "./components/ApprovalCard.svelte";
  import { renderMarkdown } from "./lib/markdown.js";
  import {
    createInquiry,
    fetchState,
    newRunToken,
    resetSession,
    setFaults,
    submitApproval,
    subscribeEvents,
    subscribeInquiryStream,
  } from "./lib/api.js";

  let stateView = $state({
    presets: [],
    inquiries: [],
    faults: { aws_rights_offline: false, gcp_audience_offline: false },
    aws_task_queue: "agent-across-clouds",
    gcp_task_queue: "agent-across-clouds-gcp",
    default_model: "gemini-4-hydrogen",
    temporal_namespace: "default",
    worker_deployments_url: "",
  });

  let selectedId = $state("");
  let promptInput = $state("");
  let submittingInquiry = $state(false);
  let submittingApproval = $state(false);
  let errorMessage = $state("");
  let streamStatus = $state("connecting");
  let thoughtsByInquiry = $state({});

  const activeInquiry = $derived.by(() => {
    const list = stateView.inquiries || [];
    if (list.length === 0) return null;
    return list.find((item) => item.id === selectedId) || list[0];
  });

  // Newest steps appear first so active LLM thinking and tool calls stay at the top.
  const orderedSteps = $derived(
    activeInquiry ? [...(activeInquiry.steps || [])].reverse() : [],
  );

  // Subscribe to the workflow's native workflowstreams topic only while it is
  // actively running so sleeping HITL approvals stay at zero serverless compute.
  $effect(() => {
    const id = activeInquiry?.id;
    const status = activeInquiry?.status;
    if (!id || status !== "running") return;

    return subscribeInquiryStream(id, (chunk) => {
      if (!chunk.thought) return;
      const existing = thoughtsByInquiry[id] || {};
      const prev = existing[chunk.turn] || "";
      const nextTurnThought = chunk.partial ? prev + chunk.thought : chunk.thought;
      thoughtsByInquiry = {
        ...thoughtsByInquiry,
        [id]: { ...existing, [chunk.turn]: nextTurnThought },
      };
    });
  });

  const isBusy = $derived(
    (stateView.inquiries || []).some((i) => i.status === "running"),
  );

  function applyState(next) {
    stateView = next;
    if (!selectedId && next.inquiries?.length > 0) {
      selectedId = next.inquiries[0].id;
    } else if (selectedId && next.inquiries?.length > 0 && !next.inquiries.some((i) => i.id === selectedId)) {
      selectedId = next.inquiries[0].id;
    }
  }

  onMount(() => {
    fetchState()
      .then(applyState)
      .catch((err) => {
        errorMessage = err.message;
      });
    const unsubscribe = subscribeEvents(applyState, (s) => {
      streamStatus = s;
    });
    return unsubscribe;
  });

  async function runInquiry(promptText) {
    const prompt = promptText.trim();
    if (!prompt || submittingInquiry) return;
    errorMessage = "";
    submittingInquiry = true;
    const token = newRunToken();
    try {
      const created = await createInquiry(token, prompt);
      stateView = {
        ...stateView,
        inquiries: [created, ...(stateView.inquiries || []).filter((i) => i.id !== created.id)],
      };
      selectedId = created.id;
      promptInput = "";
    } catch (err) {
      errorMessage = err.message;
    } finally {
      submittingInquiry = false;
    }
  }

  async function handleApproval(decision) {
    if (!activeInquiry || submittingApproval) return;
    errorMessage = "";
    submittingApproval = true;
    try {
      const updated = await submitApproval(activeInquiry.id, decision);
      stateView = {
        ...stateView,
        inquiries: (stateView.inquiries || []).map((item) =>
          item.id === activeInquiry.id ? { ...item, ...updated } : item,
        ),
      };
    } catch (err) {
      errorMessage = err.message;
    } finally {
      submittingApproval = false;
    }
  }

  async function toggleFault(field) {
    errorMessage = "";
    const previous = { ...stateView.faults };
    const next = { ...previous, [field]: !previous[field] };
    stateView = { ...stateView, faults: next };
    try {
      const confirmed = await setFaults(next);
      stateView = { ...stateView, faults: confirmed };
    } catch (err) {
      stateView = { ...stateView, faults: previous };
      errorMessage = err.message;
    }
  }

  async function handleReset() {
    errorMessage = "";
    try {
      const fresh = await resetSession();
      selectedId = "";
      applyState(fresh);
    } catch (err) {
      errorMessage = err.message;
    }
  }

  function displayStatus(inquiry) {
    if (inquiry.pending_retries?.length > 0 && inquiry.status === "running") {
      return { cls: "retrying", label: "Retrying" };
    }
    switch (inquiry.status) {
      case "awaiting_approval":
        return { cls: "awaiting_approval", label: "Awaiting Release Approval" };
      case "completed":
        return { cls: "completed", label: "Completed" };
      case "timed_out":
        return { cls: "timed_out", label: "Timed Out" };
      case "failed":
        return { cls: "failed", label: "Failed" };
      default:
        return { cls: "running", label: "Running" };
    }
  }
</script>

<Starfield busy={isBusy} />

<div class="shell">
  <header class="topbar">
    <div class="brand-block">
      <span class="eyebrow">
        MULTI-CLOUD ADK AGENT · {stateView.aws_task_queue} (AWS) · {stateView.gcp_task_queue} (GCP)
      </span>
      <h1 class="app-title">Release Operations</h1>
    </div>

    <div class="topbar-controls">
      <button
        class="service-switch"
        class:offline={stateView.faults.aws_rights_offline}
        onclick={() => toggleFault("aws_rights_offline")}
      >
        <span class="dot {stateView.faults.aws_rights_offline ? 'offline' : 'online'}"></span>
        AWS Rights: {stateView.faults.aws_rights_offline ? "Offline" : "Online"}
      </button>

      <button
        class="service-switch"
        class:offline={stateView.faults.gcp_audience_offline}
        onclick={() => toggleFault("gcp_audience_offline")}
      >
        <span class="dot {stateView.faults.gcp_audience_offline ? 'offline' : 'online'}"></span>
        GCP Audience: {stateView.faults.gcp_audience_offline ? "Offline" : "Online"}
      </button>

      {#if stateView.worker_deployments_url}
        <a class="btn-outline" href={stateView.worker_deployments_url} target="_blank" rel="noreferrer">
          Worker Deployments ↗
        </a>
      {/if}

      <button class="btn-outline" onclick={handleReset}>Reset</button>
    </div>
  </header>

  {#if errorMessage}
    <div class="error-banner" role="alert">{errorMessage}</div>
  {/if}

  <main class="workspace">
    <aside class="panel-stack">
      <section class="panel">
        <h2 class="section-label">Release Inquiries</h2>
        <div class="preset-list">
          {#each stateView.presets as preset (preset.id)}
            <button
              class="preset-btn"
              disabled={submittingInquiry}
              onclick={() => runInquiry(preset.prompt)}
            >
              <span class="preset-title">{preset.label}</span>
              <span class="preset-desc">{preset.prompt}</span>
            </button>
          {/each}
        </div>

        <form
          class="composer"
          onsubmit={(e) => {
            e.preventDefault();
            runInquiry(promptInput);
          }}
        >
          <textarea
            rows="3"
            placeholder="Ask about a Title, Territory rights, or Audience Demand…"
            bind:value={promptInput}
            disabled={submittingInquiry}
          ></textarea>
          <button class="btn-primary" type="submit" disabled={submittingInquiry || !promptInput.trim()}>
            {submittingInquiry ? "Starting Workflow…" : "Run Release Inquiry"}
          </button>
        </form>
      </section>

      <section class="panel">
        <div class="step-head" style="margin-bottom: 0.7rem;">
          <h2 class="section-label" style="margin: 0;">Session Runs</h2>
          <span class="meta-chip">{streamStatus}</span>
        </div>

        {#if (stateView.inquiries || []).length === 0}
          <div class="empty-state" style="padding: 1.25rem 0.75rem;">
            No Release Inquiries started in this session yet.
          </div>
        {:else}
          <div class="inquiry-list">
            {#each stateView.inquiries as item (item.id)}
              {@const st = displayStatus(item)}
              <button
                class="inquiry-item"
                class:active={activeInquiry?.id === item.id}
                onclick={() => (selectedId = item.id)}
              >
                <div class="inquiry-item-head">
                  <span class="meta-chip">{item.id.slice(-8)}</span>
                  <span class="status-pill {st.cls}">{st.label}</span>
                </div>
                <div class="inquiry-item-prompt">{item.prompt}</div>
              </button>
            {/each}
          </div>
        {/if}
      </section>
    </aside>

    <section class="panel">
      {#if !activeInquiry}
        <div class="empty-state">
          <p style="margin: 0 0 0.4rem; color: var(--off-white); font-size: 1rem;">
            Select a preset or submit a Release Inquiry
          </p>
          <p style="margin: 0; font-size: 0.85rem;">
            Each run executes one Google ADK ReACT Workflow dispatching Content &amp; Rights tools in AWS and Audience Demand tools in GCP.
          </p>
        </div>
      {:else}
        {@const st = displayStatus(activeInquiry)}
        <div class="detail-header">
          <div style="flex: 1; min-width: 240px;">
            <span class="status-pill {st.cls}">{st.label}</span>
            <p class="detail-prompt">{activeInquiry.prompt}</p>
            <div class="meta-row">
              <span class="meta-chip">workflow: {activeInquiry.id}</span>
              <span class="meta-chip">model: {activeInquiry.model || stateView.default_model}</span>
            </div>
          </div>

          {#if activeInquiry.temporal_ui_url}
            <a class="btn-outline" href={activeInquiry.temporal_ui_url} target="_blank" rel="noreferrer">
              Open in Temporal UI ↗
            </a>
          {/if}
        </div>

        {#if activeInquiry.pending_retries?.length > 0}
          {#each activeInquiry.pending_retries as retry (retry.activity_name)}
            <div class="retry-card">
              <div class="retry-head">
                <span class="cloud-badge {retry.cloud}">
                  {retry.cloud === "gcp" ? "GCP · Cloud Run" : "AWS · AgentCore"}
                </span>
                <span>{retry.activity_name} · attempt {retry.attempt} ({retry.state})</span>
              </div>
              {#if retry.last_error}
                <div class="retry-detail">{retry.last_error}</div>
              {/if}
            </div>
          {/each}
        {/if}

        {#if activeInquiry.pending_approval}
          <ApprovalCard
            pending={activeInquiry.pending_approval}
            submitting={submittingApproval}
            onDecision={handleApproval}
          />
        {/if}

        {#if activeInquiry.final_brief}
          <section class="brief-card">
            <h2 class="section-label" style="color: var(--green);">Release Brief</h2>
            <div class="brief-body markdown-body">{@html renderMarkdown(activeInquiry.final_brief)}</div>
            {#if activeInquiry.scheduled_release}
              <div class="schedule-banner">
                SCHEDULED · {activeInquiry.scheduled_release.schedule_id} · {activeInquiry.scheduled_release.title} ·
                {(activeInquiry.scheduled_release.territories || []).join(", ")} · {activeInquiry.scheduled_release.release_date}
                ({activeInquiry.scheduled_release.locality?.region})
              </div>
            {/if}
          </section>
        {/if}

        {#if activeInquiry.error_message}
          <div class="error-banner" style="margin-bottom: 1rem;">{activeInquiry.error_message}</div>
        {/if}

        <h2 class="section-label">Execution Trace (newest first)</h2>
        {#if orderedSteps.length === 0}
          <div class="empty-state" style="padding: 1.5rem;">
            Waiting for AWS AgentCore worker to record the first ReACT turn…
          </div>
        {:else}
          <div class="steps-list">
            {#each orderedSteps as step (step.id)}
              <StepCard
                {step}
                thinking={step.kind === "llm" ? (thoughtsByInquiry[activeInquiry.id]?.[step.turn] || "") : ""}
              />
            {/each}
          </div>
        {/if}
      {/if}
    </section>
  </main>
</div>
