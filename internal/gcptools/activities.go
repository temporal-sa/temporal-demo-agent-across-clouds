package gcptools

import (
	"context"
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
	ActivityGetAudienceDemand        = "gcp_get_audience_demand"
	ActivityGetComparablePerformance = "gcp_get_comparable_performance"
)

type Activities struct {
	TemporalClient client.Client
	DataConverter  converter.DataConverter
	Getenv         func(string) string
}

func (a *Activities) GetAudienceDemand(ctx context.Context, in domain.GetAudienceDemandInput) (domain.GetAudienceDemandOutput, error) {
	if err := faults.CheckServiceOutage(ctx, a.TemporalClient, a.DataConverter, domain.ServiceGCPAudience); err != nil {
		return domain.GetAudienceDemandOutput{}, err
	}

	titleKey := strings.ToLower(strings.TrimSpace(in.Title))
	territory := strings.ToUpper(strings.TrimSpace(in.Territory))
	loc := a.locality(ctx)

	territories, ok := demandTable[titleKey]
	if !ok {
		return domain.GetAudienceDemandOutput{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("no audience demand data for title %q", in.Title),
			"DemandNotFound",
			nil,
		)
	}
	rec, ok := territories[territory]
	if !ok {
		return domain.GetAudienceDemandOutput{
			Title:                    in.Title,
			Territory:                territory,
			DemandIndex:              52,
			WatchlistAdds:            24000,
			TrailerCompletionPercent: 61.5,
			ProjectedWeek1Viewers:    260000,
			Momentum:                 "early",
			Locality:                 loc,
		}, nil
	}
	return domain.GetAudienceDemandOutput{
		Title:                    in.Title,
		Territory:                territory,
		DemandIndex:              rec.DemandIndex,
		WatchlistAdds:            rec.WatchlistAdds,
		TrailerCompletionPercent: rec.TrailerCompletionPercent,
		ProjectedWeek1Viewers:    rec.ProjectedWeek1Viewers,
		Momentum:                 rec.Momentum,
		Locality:                 loc,
	}, nil
}

func (a *Activities) GetComparablePerformance(ctx context.Context, in domain.GetComparablePerformanceInput) (domain.GetComparablePerformanceOutput, error) {
	if err := faults.CheckServiceOutage(ctx, a.TemporalClient, a.DataConverter, domain.ServiceGCPAudience); err != nil {
		return domain.GetComparablePerformanceOutput{}, err
	}

	genreKey := strings.ToLower(strings.TrimSpace(in.Genre))
	territory := strings.ToUpper(strings.TrimSpace(in.Territory))
	loc := a.locality(ctx)

	if byTerritory, ok := comparableBenchmarks[genreKey]; ok {
		if rec, ok := byTerritory[territory]; ok {
			return domain.GetComparablePerformanceOutput{
				Genre:            in.Genre,
				Territory:        territory,
				MedianWeek1Views: rec.MedianWeek1Views,
				Comparables:      rec.Comparables,
				Locality:         loc,
			}, nil
		}
	}
	return domain.GetComparablePerformanceOutput{
		Genre:            in.Genre,
		Territory:        territory,
		MedianWeek1Views: 950000,
		Comparables: []domain.ComparableTitle{
			{Title: "Catalog Genre Median", Week1Viewers: 950000, CompletionRate: 72.0, MarketingEfficiency: "medium"},
		},
		Locality: loc,
	}, nil
}

func (a *Activities) locality(ctx context.Context) domain.LocalityMeta {
	getenv := a.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	region := firstNonEmpty(getenv("CLOUD_RUN_REGION"), getenv("GOOGLE_CLOUD_REGION"), "us-central1 (local)")
	runtime := "cloud-run-worker-pool"
	if getenv("CLOUD_RUN_WORKER_POOL") == "" && getenv("K_REVISION") == "" {
		runtime = "cloudrun-local"
	}
	workerID := firstNonEmpty(getenv("K_REVISION"), getenv("CLOUD_RUN_WORKER_POOL"), getenv("TEMPORAL_WORKER_BUILD_ID"), hostname())
	info := activity.GetInfo(ctx)
	return domain.LocalityMeta{
		Cloud:          "gcp",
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
		return "gcp-worker"
	}
	return h
}
