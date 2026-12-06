package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/contrib/workflowstreams"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"golang.org/x/sync/errgroup"
	"google.golang.org/adk/v2/model"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/agent"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/faults"
)

type PendingRetryView struct {
	ActivityName string    `json:"activity_name"`
	Cloud        string    `json:"cloud"`
	Attempt      int32     `json:"attempt"`
	State        string    `json:"state"`
	LastError    string    `json:"last_error,omitempty"`
	ScheduledAt  time.Time `json:"scheduled_at,omitempty"`
}

type InquiryView struct {
	ID              string                   `json:"id"`
	RunID           string                   `json:"run_id,omitempty"`
	Prompt          string                   `json:"prompt"`
	Model           string                   `json:"model"`
	Status          domain.InquiryStatus     `json:"status"`
	Steps           []domain.StepRecord      `json:"steps"`
	PendingRetries  []PendingRetryView       `json:"pending_retries,omitempty"`
	PendingApproval *domain.PendingApproval  `json:"pending_approval,omitempty"`
	Scheduled       *domain.ReleaseScheduleRecord `json:"scheduled_release,omitempty"`
	FinalBrief      string                   `json:"final_brief,omitempty"`
	ErrorMessage    string                   `json:"error_message,omitempty"`
	StartedAt       time.Time                `json:"started_at"`
	UpdatedAt       time.Time                `json:"updated_at"`
	TemporalUIURL   string                   `json:"temporal_ui_url"`
}

type StateView struct {
	Presets              []domain.PresetInquiry `json:"presets"`
	Inquiries            []InquiryView          `json:"inquiries"`
	Faults               domain.FaultState      `json:"faults"`
	AWSTaskQueue         string                 `json:"aws_task_queue"`
	GCPTaskQueue         string                 `json:"gcp_task_queue"`
	DefaultModel         string                 `json:"default_model"`
	TemporalNamespace    string                 `json:"temporal_namespace"`
	WorkerDeploymentsURL string                 `json:"worker_deployments_url"`
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	if s.deps.StaticDir != "" {
		if _, err := os.Stat(filepath.Join(s.deps.StaticDir, "index.html")); err != nil {
			writeProblem(w, http.StatusServiceUnavailable, "frontend_missing", "Static assets missing", "index.html not found in STATIC_DIR.")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":         "ok",
		"aws_task_queue": s.deps.Config.TaskQueue,
		"gcp_task_queue": s.deps.Config.GCPTaskQueue,
	})
}

func (s *Server) handleGetState(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	watermark := s.sessions.resetWatermark(r)

	view, err := s.loadSessionState(r.Context(), sessionID, watermark)
	if err != nil {
		s.deps.Logger.Error("load session state failed", "error", err)
		writeProblem(w, http.StatusBadGateway, "temporal_unavailable", "Unable to read Temporal state", "Failed to list or describe executions for this session.")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCreateInquiry(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)

	var req struct {
		ID     string `json:"id,omitempty"`
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeProblem(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body", "Provide a JSON object with a non-empty prompt.")
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeProblem(w, http.StatusBadRequest, "validation_error", "Prompt is required", "Enter a Release Inquiry prompt.")
		return
	}

	runToken := sanitizeID(req.ID)
	if runToken == "" {
		runToken = randomHex(4)
	}
	wfID := domain.InquiryWorkflowID(s.queueScope, sessionID, runToken)
	modelName := s.defaultModel()

	now := time.Now().UTC()
	initialMemo := domain.InquiryMemo{
		Prompt:    prompt,
		Model:     modelName,
		Status:    domain.StatusRunning,
		Steps:     []domain.StepRecord{},
		UpdatedAt: now,
	}

	run, err := s.deps.Temporal.ExecuteWorkflow(
		r.Context(),
		client.StartWorkflowOptions{
			ID:                       wfID,
			TaskQueue:                s.deps.Config.TaskQueue,
			WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
			Memo: map[string]any{
				domain.InquiryMemoKey: initialMemo,
			},
		},
		domain.InquiryWorkflow,
		domain.ReleaseInquiryInput{
			Prompt:       prompt,
			Model:        modelName,
			GCPTaskQueue: s.deps.Config.GCPTaskQueue,
			StreamTopic:  domain.ModelStreamTopic,
		},
	)
	if err != nil {
		var already *serviceerror.WorkflowExecutionAlreadyStarted
		if errors.As(err, &already) {
			writeProblem(w, http.StatusConflict, "duplicate_inquiry", "Inquiry already exists", "An inquiry with this ID is already running.")
			return
		}
		s.deps.Logger.Error("start inquiry failed", "workflow_id", wfID, "error", err)
		writeProblem(w, http.StatusBadGateway, "temporal_error", "Failed to start Release Inquiry", "Temporal rejected the workflow start request.")
		return
	}

	view := InquiryView{
		ID:            wfID,
		RunID:         run.GetRunID(),
		Prompt:        prompt,
		Model:         modelName,
		Status:        domain.StatusRunning,
		Steps:         []domain.StepRecord{},
		StartedAt:     now,
		UpdatedAt:     now,
		TemporalUIURL: s.workflowUIURL(wfID, run.GetRunID()),
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Server) handleApproveRelease(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	wfID := r.PathValue("id")
	if !s.ownsInquiry(sessionID, wfID) {
		writeProblem(w, http.StatusNotFound, "inquiry_not_found", "Inquiry not found", "The requested Release Inquiry does not belong to this session.")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var decision domain.ApprovalDecision
	if err := json.NewDecoder(r.Body).Decode(&decision); err != nil {
		writeProblem(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body", "Provide an ApprovalDecision JSON object.")
		return
	}

	// Bound how long the API waits for the AgentCore worker to accept and validate
	// the Update (first cold start can take several seconds on serverless).
	updateCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	handle, err := s.deps.Temporal.UpdateWorkflow(updateCtx, client.UpdateWorkflowOptions{
		WorkflowID:   wfID,
		UpdateName:   domain.UpdateApproveRelease,
		Args:         []any{decision},
		WaitForStage: client.WorkflowUpdateStageCompleted,
	})
	if err != nil {
		var appErr *temporal.ApplicationError
		if errors.As(err, &appErr) && (appErr.Type() == "NoPendingApproval" || appErr.Type() == "StaleApproval") {
			writeProblem(w, http.StatusConflict, "approval_conflict", "Approval not applicable", appErr.Message())
			return
		}
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			writeProblem(w, http.StatusNotFound, "inquiry_not_found", "Inquiry not found", "Workflow execution was not found.")
			return
		}
		s.deps.Logger.Error("approval update failed", "workflow_id", wfID, "error", err)
		writeProblem(w, http.StatusBadGateway, "update_failed", "Unable to deliver Release Approval", "The Release Approval Update did not complete.")
		return
	}

	var updated domain.InquiryMemo
	if err := handle.Get(updateCtx, &updated); err != nil {
		var appErr *temporal.ApplicationError
		if errors.As(err, &appErr) && (appErr.Type() == "NoPendingApproval" || appErr.Type() == "StaleApproval") {
			writeProblem(w, http.StatusConflict, "approval_conflict", "Approval not applicable", appErr.Message())
			return
		}
		s.deps.Logger.Error("approval update result failed", "workflow_id", wfID, "error", err)
		writeProblem(w, http.StatusBadGateway, "update_failed", "Approval Update failed", "Could not read updated inquiry state.")
		return
	}

	view := InquiryView{
		ID:              wfID,
		Prompt:          updated.Prompt,
		Model:           updated.Model,
		Status:          updated.Status,
		Steps:           updated.Steps,
		PendingApproval: updated.PendingApproval,
		Scheduled:       updated.ScheduledRelease,
		FinalBrief:      updated.FinalBrief,
		ErrorMessage:    updated.ErrorMessage,
		UpdatedAt:       updated.UpdatedAt,
		TemporalUIURL:   s.workflowUIURL(wfID, ""),
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetFaults(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	var next domain.FaultState
	if err := json.NewDecoder(r.Body).Decode(&next); err != nil {
		writeProblem(w, http.StatusBadRequest, "invalid_json", "Invalid JSON body", "Provide aws_rights_offline and gcp_audience_offline booleans.")
		return
	}
	next.UpdatedAt = time.Now().UTC()
	faultsID := domain.FaultsWorkflowID(s.queueScope, sessionID)

	if !next.AWSRightsOffline && !next.GCPAudienceOffline {
		_ = s.deps.Temporal.SignalWorkflow(r.Context(), faultsID, "", domain.SignalClearFaults, struct{}{})
		writeJSON(w, http.StatusOK, next)
		return
	}

	_, err := s.deps.Temporal.SignalWithStartWorkflow(
		r.Context(),
		faultsID,
		domain.SignalSetFaults,
		next,
		client.StartWorkflowOptions{
			ID:        faultsID,
			TaskQueue: s.deps.Config.TaskQueue,
			Memo: map[string]any{
				domain.FaultsMemoKey: next,
			},
		},
		domain.FaultsWorkflow,
		next,
	)
	if err != nil {
		s.deps.Logger.Error("set faults failed", "workflow_id", faultsID, "error", err)
		writeProblem(w, http.StatusBadGateway, "fault_update_failed", "Failed to update downstream service state", "Temporal rejected the fault control signal.")
		return
	}
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	now := time.Now().UTC()
	s.sessions.setResetWatermark(w, r, now)

	// Clear active outage toggles and terminate still-running inquiries for this
	// session so reset never leaves orphan retries burning Actions on Cloud.
	faultsID := domain.FaultsWorkflowID(s.queueScope, sessionID)
	_ = s.deps.Temporal.SignalWorkflow(r.Context(), faultsID, "", domain.SignalClearFaults, struct{}{})

	prefix := s.inquiryPrefix(sessionID)
	resp, err := s.deps.Temporal.ListWorkflow(r.Context(), &workflowservice.ListWorkflowExecutionsRequest{
		Namespace: s.deps.Config.Namespace,
		PageSize:  20,
		Query:     fmt.Sprintf(`WorkflowId STARTS_WITH %q AND ExecutionStatus = "Running"`, prefix),
	})
	if err == nil {
		g, gctx := errgroup.WithContext(r.Context())
		g.SetLimit(8)
		for _, exec := range resp.GetExecutions() {
			id := exec.GetExecution().GetWorkflowId()
			runID := exec.GetExecution().GetRunId()
			g.Go(func() error {
				_ = s.deps.Temporal.TerminateWorkflow(gctx, id, runID, "session reset")
				return nil
			})
		}
		_ = g.Wait()
	}

	writeJSON(w, http.StatusOK, StateView{
		Presets:              domain.Presets,
		Inquiries:            []InquiryView{},
		Faults:               domain.FaultState{UpdatedAt: now},
		AWSTaskQueue:         s.deps.Config.TaskQueue,
		GCPTaskQueue:         s.deps.Config.GCPTaskQueue,
		DefaultModel:         s.defaultModel(),
		TemporalNamespace:    s.deps.Config.Namespace,
		WorkerDeploymentsURL: s.workerDeploymentsURL(),
	})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	watermark := s.sessions.resetWatermark(r)

	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		writeProblem(w, http.StatusInternalServerError, "sse_unsupported", "Streaming unsupported", "Response writer cannot support Server-Sent Events.")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	var lastHash [32]byte
	haveSent := false

	sendSnapshot := func() bool {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		view, err := s.loadSessionState(ctx, sessionID, watermark)
		if err != nil {
			return true
		}
		raw, err := json.Marshal(view)
		if err != nil {
			return true
		}
		sum := sha256.Sum256(raw)
		if haveSent && sum == lastHash {
			return true
		}
		lastHash = sum
		haveSent = true
		if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", raw); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	if !sendSnapshot() {
		return
	}

	pollTicker := time.NewTicker(1 * time.Second)
	defer pollTicker.Stop()
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.deps.ShutdownCtx.Done():
			return
		case <-pollTicker.C:
			if !sendSnapshot() {
				return
			}
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
	}
}

type streamChunkEvent struct {
	Turn     int    `json:"turn"`
	Thought  string `json:"thought,omitempty"`
	Text     string `json:"text,omitempty"`
	Partial  bool   `json:"partial"`
	DoneTurn bool   `json:"done_turn"`
}

// handleInquiryStream forwards live model thinking and text chunks from the
// Workflow's native workflowstreams topic to the browser over SSE.
func (s *Server) handleInquiryStream(w http.ResponseWriter, r *http.Request) {
	sessionID := s.sessions.resolveSession(w, r)
	wfID := r.PathValue("id")
	if !s.ownsInquiry(sessionID, wfID) {
		writeProblem(w, http.StatusNotFound, "inquiry_not_found", "Inquiry not found", "The requested Release Inquiry does not belong to this session.")
		return
	}

	rc := http.NewResponseController(w)
	if err := rc.SetWriteDeadline(time.Time{}); err != nil {
		writeProblem(w, http.StatusInternalServerError, "sse_unsupported", "Streaming unsupported", "Response writer cannot support Server-Sent Events.")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	_ = rc.Flush()

	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-s.deps.ShutdownCtx.Done():
			cancel()
		case <-streamCtx.Done():
		}
	}()

	wsc := workflowstreams.NewClient(s.deps.Temporal, wfID, workflowstreams.Options{})
	defer func() { _ = wsc.Close(context.Background()) }()

	turn := 1
	for item, err := range wsc.Subscribe(streamCtx, workflowstreams.SubscribeOptions{
		Topics:       []string{domain.ModelStreamTopic},
		PollCooldown: 150 * time.Millisecond,
	}) {
		if err != nil {
			break
		}
		var resp model.LLMResponse
		if err := converter.GetDefaultDataConverter().FromPayload(item.Data, &resp); err != nil {
			continue
		}
		var thought, text strings.Builder
		if resp.Content != nil {
			for _, p := range resp.Content.Parts {
				if p == nil || p.Text == "" {
					continue
				}
				if p.Thought {
					thought.WriteString(p.Text)
				} else {
					text.WriteString(p.Text)
				}
			}
		}
		// Gemini emits partial chunks followed by one non-partial aggregate
		// response per model turn; advance turn only after that aggregate.
		doneTurn := !resp.Partial
		if thought.Len() > 0 || text.Len() > 0 || doneTurn {
			raw, err := json.Marshal(streamChunkEvent{
				Turn:     turn,
				Thought:  thought.String(),
				Text:     text.String(),
				Partial:  resp.Partial,
				DoneTurn: doneTurn,
			})
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: chunk\ndata: %s\n\n", raw); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
		if doneTurn {
			turn++
		}
	}
	_, _ = fmt.Fprint(w, "event: done\ndata: {}\n\n")
	_ = rc.Flush()
}

func (s *Server) loadSessionState(ctx context.Context, sessionID string, watermark time.Time) (StateView, error) {
	faultsID := domain.FaultsWorkflowID(s.queueScope, sessionID)
	prefix := s.inquiryPrefix(sessionID)

	var (
		faultState domain.FaultState
		listResp   *workflowservice.ListWorkflowExecutionsResponse
	)

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		st, err := faults.ReadFaultState(gctx, s.deps.Temporal, s.dataConverter(), faultsID)
		if err == nil {
			faultState = st
		}
		return nil
	})
	g.Go(func() error {
		var err error
		listResp, err = s.deps.Temporal.ListWorkflow(gctx, &workflowservice.ListWorkflowExecutionsRequest{
			Namespace: s.deps.Config.Namespace,
			PageSize:  20,
			Query:     fmt.Sprintf(`WorkflowId STARTS_WITH %q`, prefix),
		})
		return err
	})
	if err := g.Wait(); err != nil {
		return StateView{}, err
	}

	execs := listResp.GetExecutions()
	views := make([]InquiryView, 0, len(execs))
	described := make([]*InquiryView, len(execs))

	dg, dgctx := errgroup.WithContext(ctx)
	dg.SetLimit(8)
	for i, exec := range execs {
		startTime := exec.GetStartTime().AsTime()
		if !watermark.IsZero() && startTime.Before(watermark) {
			continue
		}
		id := exec.GetExecution().GetWorkflowId()
		runID := exec.GetExecution().GetRunId()
		idx := i
		dg.Go(func() error {
			desc, err := s.deps.Temporal.DescribeWorkflowExecution(dgctx, id, runID)
			if err != nil {
				return nil
			}
			v := s.buildInquiryView(id, runID, desc)
			described[idx] = &v
			return nil
		})
	}
	_ = dg.Wait()

	for _, v := range described {
		if v != nil {
			views = append(views, *v)
		}
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].StartedAt.After(views[j].StartedAt)
	})

	return StateView{
		Presets:              domain.Presets,
		Inquiries:            views,
		Faults:               faultState,
		AWSTaskQueue:         s.deps.Config.TaskQueue,
		GCPTaskQueue:         s.deps.Config.GCPTaskQueue,
		DefaultModel:         s.defaultModel(),
		TemporalNamespace:    s.deps.Config.Namespace,
		WorkerDeploymentsURL: s.workerDeploymentsURL(),
	}, nil
}

func (s *Server) buildInquiryView(wfID, runID string, desc *workflowservice.DescribeWorkflowExecutionResponse) InquiryView {
	info := desc.GetWorkflowExecutionInfo()
	var memo domain.InquiryMemo
	if payload := info.GetMemo().GetFields()[domain.InquiryMemoKey]; payload != nil {
		_ = s.dataConverter().FromPayload(payload, &memo)
	}
	if memo.Steps == nil {
		memo.Steps = []domain.StepRecord{}
	}

	status := memo.Status
	if status == "" {
		status = domain.StatusRunning
	}
	switch info.GetStatus() {
	case enumspb.WORKFLOW_EXECUTION_STATUS_FAILED,
		enumspb.WORKFLOW_EXECUTION_STATUS_CANCELED,
		enumspb.WORKFLOW_EXECUTION_STATUS_TERMINATED:
		if status == domain.StatusRunning || status == domain.StatusAwaitingApproval {
			status = domain.StatusFailed
		}
	case enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT:
		status = domain.StatusTimedOut
	}

	var retries []PendingRetryView
	for _, pa := range desc.GetPendingActivities() {
		name := pa.GetActivityType().GetName()
		if pa.GetAttempt() <= 1 && pa.GetLastFailure() == nil {
			continue
		}
		cloud := "aws"
		if strings.HasPrefix(name, "gcp_") {
			cloud = "gcp"
		}
		var scheduled time.Time
		if ts := pa.GetScheduledTime(); ts != nil {
			scheduled = ts.AsTime()
		}
		retries = append(retries, PendingRetryView{
			ActivityName: name,
			Cloud:        cloud,
			Attempt:      pa.GetAttempt(),
			State:        strings.ToLower(strings.TrimPrefix(pa.GetState().String(), "PENDING_ACTIVITY_STATE_")),
			LastError:    pa.GetLastFailure().GetMessage(),
			ScheduledAt:  scheduled,
		})
	}

	startedAt := info.GetStartTime().AsTime()
	updatedAt := memo.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = startedAt
	}

	return InquiryView{
		ID:              wfID,
		RunID:           runID,
		Prompt:          memo.Prompt,
		Model:           memo.Model,
		Status:          status,
		Steps:           memo.Steps,
		PendingRetries:  retries,
		PendingApproval: memo.PendingApproval,
		Scheduled:       memo.ScheduledRelease,
		FinalBrief:      memo.FinalBrief,
		ErrorMessage:    memo.ErrorMessage,
		StartedAt:       startedAt,
		UpdatedAt:       updatedAt,
		TemporalUIURL:   s.workflowUIURL(wfID, runID),
	}
}

func (s *Server) inquiryPrefix(sessionID string) string {
	return fmt.Sprintf("inquiry-%s-%s-", s.queueScope, sessionID)
}

func (s *Server) ownsInquiry(sessionID, wfID string) bool {
	return strings.HasPrefix(wfID, s.inquiryPrefix(sessionID))
}

func (s *Server) defaultModel() string {
	if strings.TrimSpace(s.deps.DefaultModel) != "" {
		return s.deps.DefaultModel
	}
	return agent.DefaultModel
}

func (s *Server) workflowUIURL(wfID, runID string) string {
	ns := url.PathEscape(s.deps.Config.Namespace)
	id := url.PathEscape(wfID)
	if runID != "" {
		return fmt.Sprintf("%s/namespaces/%s/workflows/%s/%s/history", s.deps.Config.UIURL, ns, id, url.PathEscape(runID))
	}
	return fmt.Sprintf("%s/namespaces/%s/workflows/%s", s.deps.Config.UIURL, ns, id)
}

func (s *Server) workerDeploymentsURL() string {
	ns := url.PathEscape(s.deps.Config.Namespace)
	return fmt.Sprintf("%s/namespaces/%s/worker-deployments", s.deps.Config.UIURL, ns)
}

func sanitizeID(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || len(raw) > 24 {
		return ""
	}
	for _, r := range raw {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return raw
}
