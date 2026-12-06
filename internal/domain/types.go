package domain

import (
	"fmt"
	"strings"
	"time"
)

const (
	InquiryMemoKey  = "inquiry"
	FaultsMemoKey   = "faults"
	InquiryWorkflow = "ReleaseInquiryWorkflow"
	FaultsWorkflow  = "SessionFaultsWorkflow"

	UpdateApproveRelease = "approve_release"
	SignalSetFaults      = "set_faults"
	SignalClearFaults    = "clear_faults"

	ServiceAWSRights   = "aws_rights"
	ServiceGCPAudience = "gcp_audience"
)

type InquiryStatus string

const (
	StatusRunning          InquiryStatus = "running"
	StatusAwaitingApproval InquiryStatus = "awaiting_approval"
	StatusCompleted        InquiryStatus = "completed"
	StatusFailed           InquiryStatus = "failed"
	StatusTimedOut         InquiryStatus = "timed_out"
)

type ReleaseInquiryInput struct {
	Prompt       string `json:"prompt"`
	Model        string `json:"model,omitempty"`
	GCPTaskQueue string `json:"gcp_task_queue,omitempty"`
}

type LocalityMeta struct {
	Cloud          string `json:"cloud"`
	ComputeRuntime string `json:"compute_runtime"`
	Region         string `json:"region"`
	TaskQueue      string `json:"task_queue"`
	WorkerID       string `json:"worker_id"`
}

type StepRecord struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // "llm", "tool", "approval"
	Turn      int       `json:"turn,omitempty"`
	Label     string    `json:"label"`
	ToolName  string    `json:"tool_name,omitempty"`
	Cloud     string    `json:"cloud"` // "aws" or "gcp"
	Runtime   string    `json:"runtime,omitempty"`
	Region    string    `json:"region,omitempty"`
	TaskQueue string    `json:"task_queue,omitempty"`
	WorkerID  string    `json:"worker_id,omitempty"`
	Status       string    `json:"status"` // "running", "retrying", "completed", "awaiting_approval", "approved", "rejected", "failed"
	Summary      string    `json:"summary,omitempty"`
	Thinking     string    `json:"thinking,omitempty"`
	RetryAttempt int32     `json:"retry_attempt,omitempty"`
	RetryError   string    `json:"retry_error,omitempty"`
	Timestamp    time.Time `json:"timestamp"`
}

type PendingApproval struct {
	FunctionCallID string   `json:"function_call_id"`
	Title          string   `json:"title"`
	Territories    []string `json:"territories"`
	ReleaseDate    string   `json:"release_date"`
	Rationale      string   `json:"rationale"`
	Hint           string   `json:"hint"`
}

type ApprovalDecision struct {
	FunctionCallID string `json:"function_call_id"`
	Approved       bool   `json:"approved"`
	OperatorNote   string `json:"operator_note,omitempty"`
}

type ReleaseScheduleRecord struct {
	ScheduleID  string       `json:"schedule_id"`
	Title       string       `json:"title"`
	Territories []string     `json:"territories"`
	ReleaseDate string       `json:"release_date"`
	Status      string       `json:"status"`
	Rationale   string       `json:"rationale"`
	ApprovedBy  string       `json:"approved_by,omitempty"`
	Locality    LocalityMeta `json:"locality"`
}

type InquiryMemo struct {
	Prompt           string                 `json:"prompt"`
	Model            string                 `json:"model"`
	Status           InquiryStatus          `json:"status"`
	Steps            []StepRecord           `json:"steps"`
	PendingApproval  *PendingApproval       `json:"pending_approval,omitempty"`
	ScheduledRelease *ReleaseScheduleRecord `json:"scheduled_release,omitempty"`
	FinalBrief       string                 `json:"final_brief,omitempty"`
	ErrorMessage     string                 `json:"error_message,omitempty"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

type FaultState struct {
	AWSRightsOffline   bool      `json:"aws_rights_offline"`
	GCPAudienceOffline bool      `json:"gcp_audience_offline"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// InquiryWorkflowID and FaultsWorkflowID share a deterministic naming contract
// so Activities can locate the caller's fault-control Workflow from
// activity.GetInfo(ctx).WorkflowExecution.ID without polluting tool schemas.
func InquiryWorkflowID(queueScope, sessionID, runID string) string {
	return fmt.Sprintf("inquiry-%s-%s-%s", queueScope, sessionID, runID)
}

func FaultsWorkflowID(queueScope, sessionID string) string {
	return fmt.Sprintf("faults-%s-%s", queueScope, sessionID)
}

func FaultsWorkflowIDFromInquiry(inquiryWorkflowID string) string {
	parts := strings.Split(inquiryWorkflowID, "-")
	if len(parts) < 4 || parts[0] != "inquiry" {
		return ""
	}
	return fmt.Sprintf("faults-%s-%s", parts[1], parts[2])
}

// --- AWS Content & Rights tool contracts ---

type GetTitleAssetsInput struct {
	Title     string `json:"title" jsonschema:"Title name in the streaming catalog (leave empty to list all titles)"`
	Territory string `json:"territory,omitempty" jsonschema:"Optional Territory code such as US, UK, DE, JP, or BR"`
}

type MasterAssetInfo struct {
	Territory    string `json:"territory"`
	VideoFormat  string `json:"video_format"`
	AudioDub     string `json:"audio_dub"`
	Subtitles    string `json:"subtitles"`
	QCStatus     string `json:"qc_status"`
	DeliveryNote string `json:"delivery_note,omitempty"`
}

type TitleCatalogEntry struct {
	Title          string            `json:"title"`
	Genre          string            `json:"genre"`
	Format         string            `json:"format"`
	TargetQuarter  string            `json:"target_quarter"`
	MasterAssets   []MasterAssetInfo `json:"master_assets"`
}

type GetTitleAssetsOutput struct {
	Titles   []TitleCatalogEntry `json:"titles"`
	Locality LocalityMeta        `json:"locality"`
}

type CheckTerritoryRightsInput struct {
	Title     string `json:"title" jsonschema:"Title name to check rights clearance for"`
	Territory string `json:"territory" jsonschema:"Territory code such as US, UK, DE, JP, or BR"`
}

type CheckTerritoryRightsOutput struct {
	Title        string       `json:"title"`
	Territory    string       `json:"territory"`
	Status       string       `json:"status"` // "cleared", "pending", "blocked"
	WindowStart  string       `json:"window_start,omitempty"`
	HoldbackNote string       `json:"holdback_note,omitempty"`
	RightsHolder string       `json:"rights_holder"`
	Locality     LocalityMeta `json:"locality"`
}

type ScheduleReleaseInput struct {
	Title       string   `json:"title" jsonschema:"Title name to schedule for release"`
	Territories []string `json:"territories" jsonschema:"Cleared Territory codes to include in the Release Schedule"`
	ReleaseDate string   `json:"release_date" jsonschema:"Target launch date in YYYY-MM-DD format"`
	Rationale   string   `json:"rationale" jsonschema:"Concise launch rationale combining AWS rights/assets and GCP audience demand"`
}

type ScheduleReleaseOutput struct {
	Schedule ReleaseScheduleRecord `json:"schedule"`
}

// --- GCP Audience & Demand tool contracts ---

type GetAudienceDemandInput struct {
	Title     string `json:"title" jsonschema:"Title name to fetch audience demand signals for"`
	Territory string `json:"territory" jsonschema:"Territory code such as US, UK, DE, JP, or BR"`
}

type GetAudienceDemandOutput struct {
	Title                    string       `json:"title"`
	Territory                string       `json:"territory"`
	DemandIndex              int          `json:"demand_index"`
	WatchlistAdds            int          `json:"watchlist_adds"`
	TrailerCompletionPercent float64      `json:"trailer_completion_percent"`
	ProjectedWeek1Viewers    int          `json:"projected_week1_viewers"`
	Momentum                 string       `json:"momentum"`
	Locality                 LocalityMeta `json:"locality"`
}

type GetComparablePerformanceInput struct {
	Genre     string `json:"genre" jsonschema:"Genre such as Sci-Fi, Thriller, Drama, or Action"`
	Territory string `json:"territory" jsonschema:"Territory code such as US, UK, DE, JP, or BR"`
}

type ComparableTitle struct {
	Title              string  `json:"title"`
	Week1Viewers       int     `json:"week1_viewers"`
	CompletionRate     float64 `json:"completion_rate"`
	MarketingEfficiency string `json:"marketing_efficiency"`
}

type GetComparablePerformanceOutput struct {
	Genre            string            `json:"genre"`
	Territory        string            `json:"territory"`
	MedianWeek1Views int               `json:"median_week1_views"`
	Comparables      []ComparableTitle `json:"comparables"`
	Locality         LocalityMeta      `json:"locality"`
}

// --- Presenter presets ---

type PresetInquiry struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
}

var Presets = []PresetInquiry{
	{
		ID:     "starfall-de-jp",
		Label:  "Starfall Protocol · DE & JP launch",
		Prompt: "Evaluate Starfall Protocol for launch in DE and JP on 2026-12-18. Check master assets, territory rights, audience demand, and genre benchmarks, then schedule release only for territories that are cleared and ready.",
	},
	{
		ID:     "q3-br-priority",
		Label:  "Brazil priority · compare candidates",
		Prompt: "Compare our Sci-Fi and Thriller titles for a 2026-12-20 launch in BR using AWS rights/assets and GCP audience demand, and schedule the strongest cleared candidate.",
	},
	{
		ID:     "glass-harbor-us-uk",
		Label:  "Glass Harbor · US & UK readiness",
		Prompt: "Check whether Glass Harbor is ready to launch in US and UK on 2026-12-15, compare its projected demand against Thriller comparables, and propose a Release Schedule.",
	},
}
