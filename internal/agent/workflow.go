package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"go.temporal.io/googleadk"
	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/genai"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

const (
	DefaultModel    = "gemini-4-hydrogen"
	approvalTimeout = 24 * time.Hour

	systemInstruction = `You are a streaming Release Operations analyst evaluating Release Inquiries across two isolated clouds.
- Use AWS tools (aws_get_title_assets, aws_check_territory_rights) for Title catalog, Master Asset readiness, and Rights Clearance.
- Use GCP tools (gcp_get_audience_demand, gcp_get_comparable_performance) for Audience Demand and Comparable Performance benchmarks.
- Always consult both AWS and GCP before recommending a launch.
- Only include Territories whose Rights Clearance is "cleared" and whose Master Asset QC status is "passed" when calling aws_schedule_territory_release.
- Calling aws_schedule_territory_release pauses for human Release Approval. After approval or rejection, write a concise Release Brief summarizing AWS readiness, GCP demand, and the final Release Schedule outcome.`
)

// ReleaseInquiryWorkflow runs one Google ADK ReACT loop as a durable Temporal
// Workflow. AWS tools execute on this Workflow's default Task Queue (AgentCore);
// GCP tools route to GCPTaskQueue (Cloud Run Worker Pool).
func ReleaseInquiryWorkflow(ctx workflow.Context, in domain.ReleaseInquiryInput) (domain.InquiryMemo, error) {
	info := workflow.GetInfo(ctx)
	modelName := strings.TrimSpace(in.Model)
	if modelName == "" {
		modelName = DefaultModel
	}
	gcpQueue := temporalcfg.DeriveGCPTaskQueue(info.TaskQueueName, in.GCPTaskQueue)

	state := domain.InquiryMemo{
		Prompt:    in.Prompt,
		Model:     modelName,
		Status:    domain.StatusRunning,
		Steps:     []domain.StepRecord{},
		UpdatedAt: workflow.Now(ctx),
	}
	if err := upsertInquiryMemo(ctx, state); err != nil {
		return state, err
	}

	var decision *domain.ApprovalDecision
	if err := workflow.SetUpdateHandlerWithOptions(
		ctx,
		domain.UpdateApproveRelease,
		func(ctx workflow.Context, d domain.ApprovalDecision) (domain.InquiryMemo, error) {
			decision = &d
			status := "rejected"
			if d.Approved {
				status = "approved"
			}
			state.Steps = append(state.Steps, domain.StepRecord{
				ID:        fmt.Sprintf("approval-%d", len(state.Steps)+1),
				Kind:      "approval",
				Label:     "Release Approval",
				Cloud:     "aws",
				TaskQueue: info.TaskQueueName,
				Status:    status,
				Summary:   approvalSummary(d),
				Timestamp: workflow.Now(ctx),
			})
			state.PendingApproval = nil
			state.Status = domain.StatusRunning
			state.UpdatedAt = workflow.Now(ctx)
			_ = upsertInquiryMemo(ctx, state)
			return state, nil
		},
		workflow.UpdateHandlerOptions{
			Validator: func(d domain.ApprovalDecision) error {
				if state.PendingApproval == nil {
					return temporal.NewNonRetryableApplicationError("no Release Approval is currently pending", "NoPendingApproval", nil)
				}
				if d.FunctionCallID != "" && d.FunctionCallID != state.PendingApproval.FunctionCallID {
					return temporal.NewNonRetryableApplicationError("approval does not match the active confirmation ID", "StaleApproval", nil)
				}
				return nil
			},
		},
	); err != nil {
		return state, err
	}

	r, err := buildRunner(&state, info.TaskQueueName, gcpQueue, modelName)
	if err != nil {
		return failMemo(ctx, state, err)
	}

	adkCtx := googleadk.NewContext(ctx)
	userID := "release-ops"
	sessionID := info.WorkflowExecution.ID
	nextMsg := genai.NewContentFromText(in.Prompt, genai.RoleUser)

	for {
		var passEvents []*session.Event
		for ev, runErr := range r.Run(adkCtx, userID, sessionID, nextMsg, agent.RunConfig{}) {
			if runErr != nil {
				return failMemo(ctx, state, runErr)
			}
			if ev == nil {
				continue
			}
			passEvents = append(passEvents, ev)
			if recordEvent(&state, ev, info.TaskQueueName, gcpQueue, workflow.Now(ctx)) {
				state.UpdatedAt = workflow.Now(ctx)
				_ = upsertInquiryMemo(ctx, state)
			}
		}

		pending := googleadk.PendingConfirmations(passEvents)
		if len(pending) == 0 {
			state.Status = domain.StatusCompleted
			state.UpdatedAt = workflow.Now(ctx)
			_ = upsertInquiryMemo(ctx, state)
			return state, nil
		}

		// Pause at zero serverless compute until an operator delivers Release
		// Approval via Update or the 24h idle cap expires.
		state.PendingApproval = buildPendingApproval(pending[0])
		if pending[0].OriginalCall != nil {
			markStepAwaitingApproval(&state, pending[0].OriginalCall.ID)
		}
		state.Status = domain.StatusAwaitingApproval
		state.UpdatedAt = workflow.Now(ctx)
		if err := upsertInquiryMemo(ctx, state); err != nil {
			return state, err
		}

		decision = nil
		approved, err := workflow.AwaitWithTimeout(ctx, approvalTimeout, func() bool {
			return decision != nil
		})
		if err != nil {
			return failMemo(ctx, state, err)
		}
		if !approved {
			state.PendingApproval = nil
			state.Status = domain.StatusTimedOut
			state.ErrorMessage = "Release Approval timed out after 24 hours"
			state.UpdatedAt = workflow.Now(ctx)
			_ = upsertInquiryMemo(ctx, state)
			return state, nil
		}

		nextMsg = googleadk.ConfirmationResponse(googleadk.ConfirmationDecision{
			FunctionCallID: pending[0].FunctionCallID,
			Confirmed:      decision.Approved,
		})
		if note := strings.TrimSpace(decision.OperatorNote); note != "" {
			nextMsg.Parts = append(nextMsg.Parts, genai.NewPartFromText("Operator note: "+note))
		}
	}
}

func buildRunner(state *domain.InquiryMemo, awsQueue, gcpQueue, modelName string) (*runner.Runner, error) {
	// Capped exponential backoff keeps retries responsive during a live demo
	// outage while bounding Temporal Cloud retry Actions.
	toolRetry := &temporal.RetryPolicy{
		InitialInterval:    2 * time.Second,
		BackoffCoefficient: 1.5,
		MaximumInterval:    10 * time.Second,
		MaximumAttempts:    30,
	}
	awsOpts := workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         toolRetry,
	}
	gcpOpts := workflow.ActivityOptions{
		TaskQueue:           gcpQueue,
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         toolRetry,
	}

	getAssets, err := googleadk.ActivityAsTool(domain.GetTitleAssetsContract, googleadk.ActivityToolOptions{
		Name:            domain.ActivityGetTitleAssets,
		Description:     "Look up Title metadata and localized Master Asset readiness in AWS.",
		ActivityOptions: awsOpts,
	})
	if err != nil {
		return nil, err
	}
	checkRights, err := googleadk.ActivityAsTool(domain.CheckTerritoryRightsContract, googleadk.ActivityToolOptions{
		Name:            domain.ActivityCheckTerritoryRights,
		Description:     "Check Rights Clearance and exclusivity holdbacks for a Title in a Territory from AWS.",
		ActivityOptions: awsOpts,
	})
	if err != nil {
		return nil, err
	}
	scheduleRelease, err := googleadk.ActivityAsTool(domain.ScheduleReleaseContract, googleadk.ActivityToolOptions{
		Name:            domain.ActivityScheduleRelease,
		Description:     "Commit an approved Release Schedule for cleared Territories in AWS. Always requires human Release Approval.",
		ActivityOptions: awsOpts,
	})
	if err != nil {
		return nil, err
	}
	getDemand, err := googleadk.ActivityAsTool(domain.GetAudienceDemandContract, googleadk.ActivityToolOptions{
		Name:            domain.ActivityGetAudienceDemand,
		Description:     "Query viewer Audience Demand signals and opening-week projections for a Title in a Territory from GCP.",
		ActivityOptions: gcpOpts,
	})
	if err != nil {
		return nil, err
	}
	getComps, err := googleadk.ActivityAsTool(domain.GetComparablePerformanceContract, googleadk.ActivityToolOptions{
		Name:            domain.ActivityGetComparablePerformance,
		Description:     "Query Comparable Performance opening-week genre benchmarks for a Territory from GCP.",
		ActivityOptions: gcpOpts,
	})
	if err != nil {
		return nil, err
	}

	// Wrap scheduleRelease with ADK's native confirmation guard so it always
	// pauses for Release Approval before executing the AWS Activity.
	approvalToolset := tool.WithConfirmation(
		staticToolset{name: "aws-release-actions", tools: []tool.Tool{scheduleRelease}},
		true,
		nil,
	)

	// Heartbeats are disabled on short model turns to avoid extra Cloud Actions.
	modelOpts := workflow.ActivityOptions{
		TaskQueue:           awsQueue,
		StartToCloseTimeout: 90 * time.Second,
		HeartbeatTimeout:    -1,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    2 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    15 * time.Second,
			MaximumAttempts:    5,
		},
	}

	llmTurn := 0
	beforeModel := func(actx agent.Context, _ *model.LLMRequest) (*model.LLMResponse, error) {
		wctx, ok := googleadk.WorkflowContext(actx)
		if !ok {
			return nil, nil
		}
		llmTurn++
		now := workflow.Now(wctx)
		state.Steps = append(state.Steps, domain.StepRecord{
			ID:        fmt.Sprintf("llm-turn-%d", llmTurn),
			Kind:      "llm",
			Turn:      llmTurn,
			Label:     fmt.Sprintf("Gemini Reasoning · Turn %d", llmTurn),
			ToolName:  modelName,
			Cloud:     "aws",
			Runtime:   "bedrock-agentcore",
			TaskQueue: awsQueue,
			Status:    "running",
			Summary:   "Thinking…",
			Timestamp: now,
		})
		state.UpdatedAt = now
		_ = upsertInquiryMemo(wctx, *state)
		return nil, nil
	}

	afterModel := func(actx agent.Context, resp *model.LLMResponse, respErr error) (*model.LLMResponse, error) {
		wctx, ok := googleadk.WorkflowContext(actx)
		if !ok {
			return nil, nil
		}
		now := workflow.Now(wctx)
		targetID := fmt.Sprintf("llm-turn-%d", llmTurn)
		for i := len(state.Steps) - 1; i >= 0; i-- {
			if state.Steps[i].ID == targetID {
				if respErr != nil {
					state.Steps[i].Status = "failed"
					state.Steps[i].Summary = truncate(respErr.Error(), 200)
				} else {
					state.Steps[i].Status = "completed"
					state.Steps[i].Summary = summarizeModelResponse(resp)
					state.Steps[i].Thinking = extractModelThought(resp, 900)
				}
				state.Steps[i].Timestamp = now
				break
			}
		}
		state.UpdatedAt = now
		_ = upsertInquiryMemo(wctx, *state)
		return nil, nil
	}

	afterTool := func(actx agent.Context, t tool.Tool, _ map[string]any, result map[string]any, toolErr error) (map[string]any, error) {
		if t == nil || t.Name() == "adk_request_confirmation" {
			return nil, nil
		}
		wctx, ok := googleadk.WorkflowContext(actx)
		if !ok {
			return nil, nil
		}
		if actx.Actions() != nil && actx.Actions().SkipSummarization {
			return nil, nil
		}
		resp := result
		if resp == nil && toolErr != nil {
			resp = map[string]any{"error": toolErr.Error()}
		}
		if resp != nil {
			if msg, ok := resp["error"].(string); ok && strings.Contains(strings.ToLower(msg), "requires confirmation") {
				return nil, nil
			}
		}
		// Update each tool's Memo entry as soon as its Activity completes,
		// without waiting for sibling parallel tools in the same batch to finish.
		if applyToolResponse(state, &genai.FunctionResponse{
			ID:       actx.FunctionCallID(),
			Name:     t.Name(),
			Response: resp,
		}, awsQueue, gcpQueue, workflow.Now(wctx)) {
			state.UpdatedAt = workflow.Now(wctx)
			_ = upsertInquiryMemo(wctx, *state)
		}
		return nil, nil
	}

	root, err := llmagent.New(llmagent.Config{
		Name:                 "release_agent",
		Description:          "Evaluates Title release readiness across AWS and GCP and schedules launches after Release Approval.",
		Model:                googleadk.NewModel(modelName, googleadk.WithModelActivityOptions(modelOpts)),
		Instruction:          systemInstruction,
		Tools:                []tool.Tool{getAssets, checkRights, getDemand, getComps},
		Toolsets:             []tool.Toolset{approvalToolset},
		BeforeModelCallbacks: []llmagent.BeforeModelCallback{beforeModel},
		AfterModelCallbacks:  []llmagent.AfterModelCallback{afterModel},
		AfterToolCallbacks:   []llmagent.AfterToolCallback{afterTool},
		GenerateContentConfig: &genai.GenerateContentConfig{
			ThinkingConfig: &genai.ThinkingConfig{
				ThinkingLevel:   genai.ThinkingLevelMedium,
				IncludeThoughts: true,
			},
		},
	})
	if err != nil {
		return nil, err
	}

	return runner.New(runner.Config{
		AppName:           "release-operations",
		Agent:             root,
		SessionService:    session.InMemoryService(),
		AutoCreateSession: true,
	})
}

type staticToolset struct {
	name  string
	tools []tool.Tool
}

func (s staticToolset) Name() string                                     { return s.name }
func (s staticToolset) Tools(agent.ReadonlyContext) ([]tool.Tool, error) { return s.tools, nil }

func recordEvent(state *domain.InquiryMemo, ev *session.Event, awsQueue, gcpQueue string, now time.Time) bool {
	if ev.Content == nil {
		return false
	}
	changed := false
	for _, part := range ev.Content.Parts {
		if part == nil {
			continue
		}
		switch {
		case part.FunctionCall != nil && part.FunctionCall.Name != "adk_request_confirmation":
			cloud, queue := cloudForTool(part.FunctionCall.Name, awsQueue, gcpQueue)
			state.Steps = append(state.Steps, domain.StepRecord{
				ID:        stepID(part.FunctionCall.ID, len(state.Steps)+1),
				Kind:      "tool",
				Label:     toolLabel(part.FunctionCall.Name),
				ToolName:  part.FunctionCall.Name,
				Cloud:     cloud,
				TaskQueue: queue,
				Status:    "running",
				Summary:   summarizeToolInput(part.FunctionCall.Name, part.FunctionCall.Args),
				Timestamp: now,
			})
			changed = true

		case part.FunctionResponse != nil && part.FunctionResponse.Name != "adk_request_confirmation":
			changed = applyToolResponse(state, part.FunctionResponse, awsQueue, gcpQueue, now) || changed

		case part.Text != "" && !part.Thought && ev.Content.Role == genai.RoleModel:
			state.FinalBrief = part.Text
			changed = true
		}
	}
	return changed
}

func applyToolResponse(state *domain.InquiryMemo, resp *genai.FunctionResponse, awsQueue, gcpQueue string, now time.Time) bool {
	loc := extractLocality(resp.Response)
	cloud, queue := cloudForTool(resp.Name, awsQueue, gcpQueue)
	if loc.Cloud != "" {
		cloud = loc.Cloud
	}
	if loc.TaskQueue != "" {
		queue = loc.TaskQueue
	}

	if resp.Name == domain.ActivityScheduleRelease {
		if sched := extractSchedule(resp.Response); sched != nil {
			state.ScheduledRelease = sched
		}
	}

	status := "completed"
	if errMsg, ok := resp.Response["error"].(string); ok && strings.Contains(strings.ToLower(errMsg), "rejected") {
		status = "rejected"
	}

	idx := -1
	if resp.ID != "" {
		for i := len(state.Steps) - 1; i >= 0; i-- {
			step := &state.Steps[i]
			if step.Kind == "tool" && step.ID == resp.ID {
				idx = i
				break
			}
		}
	}
	if idx == -1 {
		for i := 0; i < len(state.Steps); i++ {
			step := &state.Steps[i]
			if step.Kind == "tool" && step.ToolName == resp.Name && (step.Status == "running" || step.Status == "awaiting_approval") {
				idx = i
				break
			}
		}
	}
	if idx >= 0 {
		step := &state.Steps[idx]
		step.Status = status
		step.Cloud = cloud
		step.Runtime = loc.ComputeRuntime
		step.Region = loc.Region
		step.TaskQueue = queue
		step.WorkerID = loc.WorkerID
		step.Summary = summarizeToolOutput(resp.Name, resp.Response)
		step.Timestamp = now
		return true
	}

	state.Steps = append(state.Steps, domain.StepRecord{
		ID:        stepID(resp.ID, len(state.Steps)+1),
		Kind:      "tool",
		Label:     toolLabel(resp.Name),
		ToolName:  resp.Name,
		Cloud:     cloud,
		Runtime:   loc.ComputeRuntime,
		Region:    loc.Region,
		TaskQueue: queue,
		WorkerID:  loc.WorkerID,
		Status:    status,
		Summary:   summarizeToolOutput(resp.Name, resp.Response),
		Timestamp: now,
	})
	return true
}

func markStepAwaitingApproval(state *domain.InquiryMemo, callID string) {
	if callID == "" {
		return
	}
	for i := len(state.Steps) - 1; i >= 0; i-- {
		if state.Steps[i].Kind == "tool" && state.Steps[i].ID == callID {
			state.Steps[i].Status = "awaiting_approval"
			return
		}
	}
}

func buildPendingApproval(pc googleadk.PendingConfirmation) *domain.PendingApproval {
	pa := &domain.PendingApproval{
		FunctionCallID: pc.FunctionCallID,
		Hint:           pc.Hint,
	}
	if pc.OriginalCall != nil && pc.OriginalCall.Args != nil {
		raw, err := json.Marshal(pc.OriginalCall.Args)
		if err == nil {
			var in domain.ScheduleReleaseInput
			if json.Unmarshal(raw, &in) == nil {
				pa.Title = in.Title
				pa.Territories = in.Territories
				pa.ReleaseDate = in.ReleaseDate
				pa.Rationale = in.Rationale
			}
		}
	}
	return pa
}

func extractLocality(resp map[string]any) domain.LocalityMeta {
	raw, err := json.Marshal(resp)
	if err != nil {
		return domain.LocalityMeta{}
	}
	var direct struct {
		Locality domain.LocalityMeta `json:"locality"`
		Schedule struct {
			Locality domain.LocalityMeta `json:"locality"`
		} `json:"schedule"`
	}
	if json.Unmarshal(raw, &direct) != nil {
		return domain.LocalityMeta{}
	}
	if direct.Locality.Cloud != "" {
		return direct.Locality
	}
	return direct.Schedule.Locality
}

func extractSchedule(resp map[string]any) *domain.ReleaseScheduleRecord {
	raw, err := json.Marshal(resp)
	if err != nil {
		return nil
	}
	var out domain.ScheduleReleaseOutput
	if json.Unmarshal(raw, &out) == nil && out.Schedule.ScheduleID != "" {
		return &out.Schedule
	}
	return nil
}

func cloudForTool(name, awsQueue, gcpQueue string) (string, string) {
	if strings.HasPrefix(name, "gcp_") {
		return "gcp", gcpQueue
	}
	return "aws", awsQueue
}

func toolLabel(name string) string {
	switch name {
	case domain.ActivityGetTitleAssets:
		return "Get Title Assets"
	case domain.ActivityCheckTerritoryRights:
		return "Check Territory Rights"
	case domain.ActivityScheduleRelease:
		return "Schedule Territory Release"
	case domain.ActivityGetAudienceDemand:
		return "Get Audience Demand"
	case domain.ActivityGetComparablePerformance:
		return "Get Comparable Performance"
	default:
		return name
	}
}

func extractModelThought(resp *model.LLMResponse, max int) string {
	if resp == nil || resp.Content == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range resp.Content.Parts {
		if p != nil && p.Thought && p.Text != "" {
			b.WriteString(p.Text)
		}
	}
	return truncate(b.String(), max)
}

func summarizeModelResponse(resp *model.LLMResponse) string {
	if resp == nil || resp.Content == nil {
		return "Completed"
	}
	var calls []string
	var text string
	for _, p := range resp.Content.Parts {
		if p == nil {
			continue
		}
		if p.FunctionCall != nil && p.FunctionCall.Name != "" {
			calls = append(calls, toolLabel(p.FunctionCall.Name))
		}
		if p.Text != "" && !p.Thought {
			text = p.Text
		}
	}
	if len(calls) > 0 {
		return fmt.Sprintf("Dispatched %d tool call(s): %s", len(calls), strings.Join(calls, ", "))
	}
	if text != "" {
		return "Synthesized Release Brief"
	}
	return "Completed"
}

func summarizeToolInput(name string, args map[string]any) string {
	if len(args) == 0 {
		return "Running"
	}
	var parts []string
	for _, key := range []string{"title", "genre", "territory", "territories", "release_date"} {
		if v, ok := args[key]; ok && v != nil && fmt.Sprint(v) != "" {
			parts = append(parts, fmt.Sprintf("%s=%v", key, v))
		}
	}
	if len(parts) == 0 {
		return "Running " + name
	}
	return strings.Join(parts, " · ")
}

func summarizeToolOutput(name string, resp map[string]any) string {
	if errMsg, ok := resp["error"].(string); ok && errMsg != "" {
		return errMsg
	}
	switch name {
	case domain.ActivityCheckTerritoryRights:
		return fmt.Sprintf("%v · %v: %v", resp["title"], resp["territory"], resp["status"])
	case domain.ActivityGetAudienceDemand:
		return fmt.Sprintf("%v · %v: demand index %v (%v)", resp["title"], resp["territory"], resp["demand_index"], resp["momentum"])
	case domain.ActivityGetComparablePerformance:
		return fmt.Sprintf("%v · %v: median week-1 %s viewers", resp["genre"], resp["territory"], formatCount(resp["median_week1_views"]))
	case domain.ActivityScheduleRelease:
		if sched := extractSchedule(resp); sched != nil {
			return fmt.Sprintf("Scheduled %s (%s) in %s for %s", sched.Title, sched.ScheduleID, strings.Join(sched.Territories, ", "), sched.ReleaseDate)
		}
	case domain.ActivityGetTitleAssets:
		if titles, ok := resp["titles"].([]any); ok {
			return fmt.Sprintf("Returned %d catalog title(s) and Master Asset status", len(titles))
		}
	}
	return "Completed"
}

func formatCount(v any) string {
	switch n := v.(type) {
	case float64:
		return fmt.Sprintf("%.0f", n)
	case int:
		return fmt.Sprintf("%d", n)
	case int64:
		return fmt.Sprintf("%d", n)
	default:
		return fmt.Sprint(v)
	}
}

func approvalSummary(d domain.ApprovalDecision) string {
	verb := "Rejected"
	if d.Approved {
		verb = "Approved"
	}
	if note := strings.TrimSpace(d.OperatorNote); note != "" {
		return fmt.Sprintf("%s — %s", verb, note)
	}
	return verb
}

func stepID(callID string, seq int) string {
	if callID != "" {
		return callID
	}
	return fmt.Sprintf("step-%d", seq)
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max-1] + "…"
}

func failMemo(ctx workflow.Context, state domain.InquiryMemo, err error) (domain.InquiryMemo, error) {
	state.Status = domain.StatusFailed
	state.ErrorMessage = err.Error()
	state.UpdatedAt = workflow.Now(ctx)
	_ = upsertInquiryMemo(ctx, state)
	return state, err
}

func upsertInquiryMemo(ctx workflow.Context, state domain.InquiryMemo) error {
	return workflow.UpsertMemo(ctx, map[string]any{
		domain.InquiryMemoKey: state,
	})
}
