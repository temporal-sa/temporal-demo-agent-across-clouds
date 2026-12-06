package awstools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/faults"
)

const (
	ActivityGetTitleAssets        = "aws_get_title_assets"
	ActivityCheckTerritoryRights  = "aws_check_territory_rights"
	ActivityScheduleRelease       = "aws_schedule_territory_release"
)

type Activities struct {
	TemporalClient client.Client
	DataConverter  converter.DataConverter
	Getenv         func(string) string
}

func (a *Activities) GetTitleAssets(ctx context.Context, in domain.GetTitleAssetsInput) (domain.GetTitleAssetsOutput, error) {
	wantTitle := strings.ToLower(strings.TrimSpace(in.Title))
	wantTerritory := strings.ToUpper(strings.TrimSpace(in.Territory))

	var matched []domain.TitleCatalogEntry
	for _, entry := range catalog {
		if wantTitle != "" && !strings.Contains(strings.ToLower(entry.Title), wantTitle) {
			continue
		}
		filtered := entry
		if wantTerritory != "" {
			var assets []domain.MasterAssetInfo
			for _, asset := range entry.MasterAssets {
				if asset.Territory == wantTerritory {
					assets = append(assets, asset)
				}
			}
			filtered.MasterAssets = assets
		}
		matched = append(matched, filtered)
	}
	if wantTitle != "" && len(matched) == 0 {
		return domain.GetTitleAssetsOutput{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("title %q not found in AWS catalog", in.Title),
			"TitleNotFound",
			nil,
		)
	}
	return domain.GetTitleAssetsOutput{
		Titles:   matched,
		Locality: a.locality(ctx),
	}, nil
}

func (a *Activities) CheckTerritoryRights(ctx context.Context, in domain.CheckTerritoryRightsInput) (domain.CheckTerritoryRightsOutput, error) {
	if err := faults.CheckServiceOutage(ctx, a.TemporalClient, a.DataConverter, domain.ServiceAWSRights); err != nil {
		return domain.CheckTerritoryRightsOutput{}, err
	}

	titleKey := strings.ToLower(strings.TrimSpace(in.Title))
	territory := strings.ToUpper(strings.TrimSpace(in.Territory))
	loc := a.locality(ctx)

	territories, ok := rightsLedger[titleKey]
	if !ok {
		return domain.CheckTerritoryRightsOutput{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("no rights record for title %q", in.Title),
			"RightsNotFound",
			nil,
		)
	}
	rec, ok := territories[territory]
	if !ok {
		return domain.CheckTerritoryRightsOutput{
			Title:        in.Title,
			Territory:    territory,
			Status:       "blocked",
			HoldbackNote: fmt.Sprintf("No distribution agreement registered for %s", territory),
			RightsHolder: "Unassigned",
			Locality:     loc,
		}, nil
	}
	return domain.CheckTerritoryRightsOutput{
		Title:        in.Title,
		Territory:    territory,
		Status:       rec.Status,
		WindowStart:  rec.WindowStart,
		HoldbackNote: rec.HoldbackNote,
		RightsHolder: rec.RightsHolder,
		Locality:     loc,
	}, nil
}

func (a *Activities) ScheduleTerritoryRelease(ctx context.Context, in domain.ScheduleReleaseInput) (domain.ScheduleReleaseOutput, error) {
	if err := faults.CheckServiceOutage(ctx, a.TemporalClient, a.DataConverter, domain.ServiceAWSRights); err != nil {
		return domain.ScheduleReleaseOutput{}, err
	}
	if strings.TrimSpace(in.Title) == "" || len(in.Territories) == 0 {
		return domain.ScheduleReleaseOutput{}, temporal.NewNonRetryableApplicationError(
			"title and at least one territory are required to schedule a release",
			"InvalidReleaseSchedule",
			nil,
		)
	}

	// Derive a deterministic schedule ID from the Activity inputs and Workflow ID
	// so retries remain idempotent.
	wfID := activity.GetInfo(ctx).WorkflowExecution.ID
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s", wfID, in.Title, strings.Join(in.Territories, ","), in.ReleaseDate)))
	scheduleID := "REL-" + strings.ToUpper(hex.EncodeToString(sum[:4]))

	return domain.ScheduleReleaseOutput{
		Schedule: domain.ReleaseScheduleRecord{
			ScheduleID:  scheduleID,
			Title:       in.Title,
			Territories: in.Territories,
			ReleaseDate: in.ReleaseDate,
			Status:      "scheduled",
			Rationale:   in.Rationale,
			Locality:    a.locality(ctx),
		},
	}, nil
}

func (a *Activities) locality(ctx context.Context) domain.LocalityMeta {
	getenv := a.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	region := firstNonEmpty(getenv("AWS_REGION"), getenv("AWS_DEFAULT_REGION"), "us-east-1 (local)")
	runtime := "bedrock-agentcore"
	if getenv("BEDROCK_AGENTCORE_RUNTIME_ID") == "" && getenv("AWS_EXECUTION_ENV") == "" {
		runtime = "agentcore-local"
	}
	workerID := firstNonEmpty(getenv("BEDROCK_AGENTCORE_RUNTIME_ID"), getenv("TEMPORAL_WORKER_BUILD_ID"), hostname())
	info := activity.GetInfo(ctx)
	return domain.LocalityMeta{
		Cloud:          "aws",
		ComputeRuntime: runtime,
		Region:         region,
		TaskQueue:      info.TaskQueue,
		WorkerID:       workerID,
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "aws-worker"
	}
	return h
}
