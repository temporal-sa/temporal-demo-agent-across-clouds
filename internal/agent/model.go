package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.temporal.io/googleadk"
	"google.golang.org/adk/v2/model"
	"google.golang.org/adk/v2/model/gemini"
	"google.golang.org/genai"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/awstools"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/gcptools"
)

// NewModelFactory returns the worker-side ModelFactory for modelName.
// When DEMO_STUB_LLM=true or no GEMINI_API_KEY is configured, it serves a
// deterministic multi-cloud ReACT planner so local container runs and CI work
// without external credentials.
func NewModelFactory(getenv func(string) string, logger *slog.Logger) (string, googleadk.ModelFactory) {
	modelName := strings.TrimSpace(getenv("GEMINI_MODEL"))
	if modelName == "" {
		modelName = DefaultModel
	}
	useStub := strings.EqualFold(strings.TrimSpace(getenv("DEMO_STUB_LLM")), "true")
	apiKey := strings.TrimSpace(getenv("GEMINI_API_KEY"))
	if apiKey == "" {
		apiKey = strings.TrimSpace(getenv("GOOGLE_API_KEY"))
	}
	baseURL := strings.TrimSpace(getenv("GOOGLE_GEMINI_BASE_URL"))

	if useStub || apiKey == "" {
		if logger != nil {
			logger.Info("using deterministic offline stub model", "model", modelName, "reason", "DEMO_STUB_LLM or missing GEMINI_API_KEY")
		}
		return modelName, func(_ context.Context, name string) (model.LLM, error) {
			return &stubModel{name: name}, nil
		}
	}

	return modelName, func(ctx context.Context, name string) (model.LLM, error) {
		cfg := &genai.ClientConfig{
			APIKey: apiKey,
			// Bound outbound Gemini calls and leave retries to Temporal's RetryPolicy.
			HTTPClient: &http.Client{Timeout: 75 * time.Second},
		}
		if baseURL != "" {
			cfg.HTTPOptions = genai.HTTPOptions{BaseURL: baseURL}
		}
		return gemini.NewModel(ctx, name, cfg)
	}
}

// stubModel drives the real ReleaseInquiryWorkflow, cross-cloud Activities, and
// native HITL confirmation loop deterministically without calling Gemini.
type stubModel struct {
	name string
}

func (m *stubModel) Name() string { return m.name }

func (m *stubModel) GenerateContent(_ context.Context, req *model.LLMRequest, stream bool) iter.Seq2[*model.LLMResponse, error] {
	return func(yield func(*model.LLMResponse, error) bool) {
		thought, resp := m.planTurnWithThought(req)
		if stream && thought != "" {
			for _, chunk := range splitWords(thought, 6) {
				if !yield(&model.LLMResponse{
					Content: &genai.Content{
						Role:  genai.RoleModel,
						Parts: []*genai.Part{{Text: chunk, Thought: true}},
					},
					Partial: true,
				}, nil) {
					return
				}
			}
		}
		resp.TurnComplete = true
		yield(resp, nil)
	}
}

func (m *stubModel) planTurnWithThought(req *model.LLMRequest) (string, *model.LLMResponse) {
	prompt, responses := inspectConversation(req.Contents)
	title, genre, territories, releaseDate := extractScenario(prompt)

	if !hasResponse(responses, awstools.ActivityGetTitleAssets) {
		thought := fmt.Sprintf(
			"Checking AWS Content & Rights first for %s across %s before consulting GCP audience signals.",
			title, strings.Join(territories, ", "),
		)
		return thought, m.planTurn(req)
	}
	if !hasResponse(responses, gcptools.ActivityGetAudienceDemand) {
		thought := fmt.Sprintf(
			"AWS asset and rights checks are back for %s. Routing Audience Demand and %s comparables to GCP Cloud Run.",
			title, genre,
		)
		return thought, m.planTurn(req)
	}
	if !hasResponse(responses, awstools.ActivityScheduleRelease) {
		cleared := clearedTerritories(responses, territories)
		thought := fmt.Sprintf(
			"Cross-cloud signals agree. Only %s are cleared and QC-passed; requesting human Release Approval for %s.",
			strings.Join(cleared, ", "), releaseDate,
		)
		return thought, m.planTurn(req)
	}
	return "Release Approval resolved. Compiling the final Release Brief from AWS and GCP results.", m.planTurn(req)
}

func splitWords(text string, groupSize int) []string {
	words := strings.Fields(text)
	var out []string
	for i := 0; i < len(words); i += groupSize {
		end := i + groupSize
		if end > len(words) {
			end = len(words)
		}
		chunk := strings.Join(words[i:end], " ")
		if end < len(words) {
			chunk += " "
		}
		out = append(out, chunk)
	}
	return out
}

func (m *stubModel) planTurn(req *model.LLMRequest) *model.LLMResponse {
	prompt, responses := inspectConversation(req.Contents)
	title, genre, territories, releaseDate := extractScenario(prompt)

	if !hasResponse(responses, awstools.ActivityGetTitleAssets) {
		parts := []*genai.Part{
			{FunctionCall: &genai.FunctionCall{
				ID:   "call-aws-assets",
				Name: awstools.ActivityGetTitleAssets,
				Args: map[string]any{"title": title},
			}},
		}
		for i, territory := range territories {
			parts = append(parts, &genai.Part{
				FunctionCall: &genai.FunctionCall{
					ID:   fmt.Sprintf("call-aws-rights-%d", i+1),
					Name: awstools.ActivityCheckTerritoryRights,
					Args: map[string]any{"title": title, "territory": territory},
				},
			})
		}
		return &model.LLMResponse{Content: &genai.Content{Role: genai.RoleModel, Parts: parts}}
	}

	if !hasResponse(responses, gcptools.ActivityGetAudienceDemand) {
		parts := []*genai.Part{}
		for i, territory := range territories {
			parts = append(parts, &genai.Part{
				FunctionCall: &genai.FunctionCall{
					ID:   fmt.Sprintf("call-gcp-demand-%d", i+1),
					Name: gcptools.ActivityGetAudienceDemand,
					Args: map[string]any{"title": title, "territory": territory},
				},
			})
		}
		parts = append(parts, &genai.Part{
			FunctionCall: &genai.FunctionCall{
				ID:   "call-gcp-comps",
				Name: gcptools.ActivityGetComparablePerformance,
				Args: map[string]any{"genre": genre, "territory": territories[0]},
			},
		})
		return &model.LLMResponse{Content: &genai.Content{Role: genai.RoleModel, Parts: parts}}
	}

	if !hasResponse(responses, awstools.ActivityScheduleRelease) {
		cleared := clearedTerritories(responses, territories)
		if len(cleared) == 0 {
			return googleadk.TextResponse(fmt.Sprintf(
				"Release Brief for %s: No requested Territories (%s) are cleared for launch yet based on AWS Rights Clearance. No Release Schedule was submitted.",
				title, strings.Join(territories, ", "),
			))
		}
		rationale := fmt.Sprintf(
			"AWS Rights Clearance and Master Assets are passed for %s; GCP Audience Demand supports opening on %s. Blocked territories are held.",
			strings.Join(cleared, ", "), releaseDate,
		)
		return googleadk.FunctionCallResponse("call-aws-schedule", awstools.ActivityScheduleRelease, map[string]any{
			"title":        title,
			"territories":  cleared,
			"release_date": releaseDate,
			"rationale":    rationale,
		})
	}

	return googleadk.TextResponse(formatStubBrief(title, territories, releaseDate, responses))
}

func inspectConversation(contents []*genai.Content) (string, []*genai.FunctionResponse) {
	var prompt string
	var responses []*genai.FunctionResponse
	for _, c := range contents {
		if c == nil {
			continue
		}
		for _, p := range c.Parts {
			if p == nil {
				continue
			}
			if prompt == "" && c.Role == genai.RoleUser && p.Text != "" {
				prompt = p.Text
			}
			if p.FunctionResponse != nil {
				responses = append(responses, p.FunctionResponse)
			}
		}
	}
	return prompt, responses
}

func hasResponse(responses []*genai.FunctionResponse, name string) bool {
	for _, r := range responses {
		if r.Name == name {
			return true
		}
	}
	return false
}

func extractScenario(prompt string) (title, genre string, territories []string, releaseDate string) {
	lower := strings.ToLower(prompt)
	switch {
	case strings.Contains(lower, "glass harbor"):
		title, genre, releaseDate = "Glass Harbor", "Thriller", "2026-12-15"
	case strings.Contains(lower, "velvet meridian"):
		title, genre, releaseDate = "Velvet Meridian", "Drama", "2026-12-18"
	case strings.Contains(lower, "iron archipelago"):
		title, genre, releaseDate = "Iron Archipelago", "Action", "2026-12-20"
	default:
		title, genre, releaseDate = "Starfall Protocol", "Sci-Fi", "2026-12-18"
	}

	for _, code := range []string{"US", "UK", "DE", "JP", "BR"} {
		if containsTerritory(prompt, code) {
			territories = append(territories, code)
		}
	}
	if len(territories) == 0 {
		if strings.Contains(lower, "brazil") {
			territories = []string{"BR"}
			releaseDate = "2026-12-20"
		} else {
			territories = []string{"DE", "JP"}
		}
	}
	return title, genre, territories, releaseDate
}

func containsTerritory(prompt, code string) bool {
	padded := " " + strings.NewReplacer(",", " ", ".", " ", "/", " ", "(", " ", ")", " ", "?", " ").Replace(prompt) + " "
	return strings.Contains(padded, " "+code+" ")
}

func clearedTerritories(responses []*genai.FunctionResponse, requested []string) []string {
	var cleared []string
	for _, r := range responses {
		if r.Name != awstools.ActivityCheckTerritoryRights {
			continue
		}
		if status, _ := r.Response["status"].(string); status == "cleared" {
			if t, _ := r.Response["territory"].(string); t != "" {
				cleared = append(cleared, t)
			}
		}
	}
	if len(cleared) == 0 {
		return requested[:1]
	}
	return cleared
}

func formatStubBrief(title string, territories []string, releaseDate string, responses []*genai.FunctionResponse) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Release Brief · %s\n\n", title)
	fmt.Fprintf(&b, "AWS Content & Rights (%s):\n", strings.Join(territories, ", "))
	for _, r := range responses {
		if r.Name == awstools.ActivityCheckTerritoryRights {
			fmt.Fprintf(&b, "- %v: %v", r.Response["territory"], r.Response["status"])
			if note, _ := r.Response["holdback_note"].(string); note != "" {
				fmt.Fprintf(&b, " (%s)", note)
			}
			b.WriteByte('\n')
		}
	}
	b.WriteString("\nGCP Audience Demand:\n")
	for _, r := range responses {
		if r.Name == gcptools.ActivityGetAudienceDemand {
			fmt.Fprintf(&b, "- %v: demand index %v (%v), projected week-1 %v viewers\n",
				r.Response["territory"], r.Response["demand_index"], r.Response["momentum"], r.Response["projected_week1_viewers"])
		}
	}
	for _, r := range responses {
		if r.Name != awstools.ActivityScheduleRelease {
			continue
		}
		raw, _ := json.Marshal(r.Response)
		if strings.Contains(strings.ToLower(string(raw)), "rejected") || r.Response["error"] != nil {
			fmt.Fprintf(&b, "\nRelease Schedule: Held per operator Release Approval decision (no launch scheduled for %s).", releaseDate)
		} else {
			fmt.Fprintf(&b, "\nRelease Schedule: Approved and committed in AWS for %s.", releaseDate)
		}
	}
	return b.String()
}
