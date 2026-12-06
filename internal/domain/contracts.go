package domain

import "context"

const (
	ActivityGetTitleAssets           = "aws_get_title_assets"
	ActivityCheckTerritoryRights     = "aws_check_territory_rights"
	ActivityScheduleRelease          = "aws_schedule_territory_release"
	ActivityGetAudienceDemand        = "gcp_get_audience_demand"
	ActivityGetComparablePerformance = "gcp_get_comparable_performance"
)

// Typed Activity contract signatures passed to googleadk.ActivityAsTool so
// ReleaseInquiryWorkflow infers tool schemas without importing cloud Activity
// implementations or datasets.
func GetTitleAssetsContract(context.Context, GetTitleAssetsInput) (GetTitleAssetsOutput, error) {
	panic("contract stub: dispatch via Temporal Activity")
}

func CheckTerritoryRightsContract(context.Context, CheckTerritoryRightsInput) (CheckTerritoryRightsOutput, error) {
	panic("contract stub: dispatch via Temporal Activity")
}

func ScheduleReleaseContract(context.Context, ScheduleReleaseInput) (ScheduleReleaseOutput, error) {
	panic("contract stub: dispatch via Temporal Activity")
}

func GetAudienceDemandContract(context.Context, GetAudienceDemandInput) (GetAudienceDemandOutput, error) {
	panic("contract stub: dispatch via Temporal Activity")
}

func GetComparablePerformanceContract(context.Context, GetComparablePerformanceInput) (GetComparablePerformanceOutput, error) {
	panic("contract stub: dispatch via Temporal Activity")
}
