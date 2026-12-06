<script>
  let { pending, submitting = false, onDecision } = $props();
  let note = $state("");

  function decide(approved) {
    onDecision({
      function_call_id: pending.function_call_id,
      approved,
      operator_note: note.trim(),
    });
  }
</script>

<section class="approval-card" aria-label="Release Approval">
  <div class="step-head">
    <div class="step-title-group">
      <span class="cloud-badge aws">AWS · AgentCore</span>
      <span class="step-name">Release Approval Required</span>
    </div>
    <span class="status-pill awaiting_approval">Awaiting Decision</span>
  </div>

  <div class="approval-grid">
    <div class="approval-kv">
      <div class="approval-k">Title</div>
      <div class="approval-v">{pending.title || "Proposed Title"}</div>
    </div>
    <div class="approval-kv">
      <div class="approval-k">Territories</div>
      <div class="approval-v">{(pending.territories || []).join(", ") || "—"}</div>
    </div>
    <div class="approval-kv">
      <div class="approval-k">Release Date</div>
      <div class="approval-v">{pending.release_date || "—"}</div>
    </div>
  </div>

  {#if pending.rationale}
    <div class="step-summary">{pending.rationale}</div>
  {/if}

  <input
    class="note-input"
    type="text"
    placeholder="Optional operator note (recorded in Temporal Workflow history)"
    bind:value={note}
    disabled={submitting}
  />

  <div class="approval-actions">
    <button class="btn-approve" disabled={submitting} onclick={() => decide(true)}>
      {submitting ? "Sending…" : "Approve Release"}
    </button>
    <button class="btn-reject" disabled={submitting} onclick={() => decide(false)}>
      Reject &amp; Hold
    </button>
  </div>
</section>
