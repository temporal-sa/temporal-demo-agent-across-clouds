package awstools

import "github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"

// catalog is private to aws-worker so Content & Rights data lives strictly
// behind the AWS Task Queue boundary.
var catalog = []domain.TitleCatalogEntry{
	{
		Title:         "Starfall Protocol",
		Genre:         "Sci-Fi",
		Format:        "Feature Film",
		TargetQuarter: "Q4 2026",
		MasterAssets: []domain.MasterAssetInfo{
			{Territory: "US", VideoFormat: "4K HDR10 / Dolby Vision", AudioDub: "EN 5.1 Atmos", Subtitles: "EN, ES", QCStatus: "passed"},
			{Territory: "DE", VideoFormat: "4K HDR10 / Dolby Vision", AudioDub: "DE 5.1, EN Atmos", Subtitles: "DE, EN", QCStatus: "passed"},
			{Territory: "JP", VideoFormat: "4K HDR10", AudioDub: "JP 5.1, EN Atmos", Subtitles: "JP, EN", QCStatus: "passed"},
			{Territory: "BR", VideoFormat: "4K HDR10", AudioDub: "PT-BR 5.1, EN Atmos", Subtitles: "PT-BR, EN", QCStatus: "passed"},
		},
	},
	{
		Title:         "Glass Harbor",
		Genre:         "Thriller",
		Format:        "Limited Series (6 eps)",
		TargetQuarter: "Q4 2026",
		MasterAssets: []domain.MasterAssetInfo{
			{Territory: "US", VideoFormat: "4K Dolby Vision", AudioDub: "EN Atmos", Subtitles: "EN, ES", QCStatus: "passed"},
			{Territory: "UK", VideoFormat: "4K Dolby Vision", AudioDub: "EN Atmos", Subtitles: "EN", QCStatus: "passed"},
			{Territory: "DE", VideoFormat: "4K HDR10", AudioDub: "DE dub in final mix", Subtitles: "DE, EN", QCStatus: "in_qc", DeliveryNote: "DE dub mix completes 2026-12-22"},
			{Territory: "BR", VideoFormat: "4K HDR10", AudioDub: "PT-BR 5.1", Subtitles: "PT-BR, EN", QCStatus: "passed"},
		},
	},
	{
		Title:         "Velvet Meridian",
		Genre:         "Drama",
		Format:        "Feature Film",
		TargetQuarter: "Q4 2026",
		MasterAssets: []domain.MasterAssetInfo{
			{Territory: "US", VideoFormat: "4K HDR10", AudioDub: "EN 5.1", Subtitles: "EN", QCStatus: "passed"},
			{Territory: "UK", VideoFormat: "4K HDR10", AudioDub: "EN 5.1", Subtitles: "EN", QCStatus: "passed"},
			{Territory: "DE", VideoFormat: "4K HDR10", AudioDub: "DE 5.1", Subtitles: "DE, EN", QCStatus: "passed"},
			{Territory: "JP", VideoFormat: "4K HDR10", AudioDub: "JP 5.1", Subtitles: "JP, EN", QCStatus: "passed"},
		},
	},
	{
		Title:         "Iron Archipelago",
		Genre:         "Action",
		Format:        "Feature Film",
		TargetQuarter: "Q1 2027",
		MasterAssets: []domain.MasterAssetInfo{
			{Territory: "US", VideoFormat: "4K Dolby Vision", AudioDub: "EN Atmos", Subtitles: "EN, ES", QCStatus: "passed"},
			{Territory: "BR", VideoFormat: "4K HDR10", AudioDub: "PT-BR 5.1", Subtitles: "PT-BR, EN", QCStatus: "passed"},
			{Territory: "JP", VideoFormat: "4K HDR10", AudioDub: "JP dub pending", Subtitles: "JP, EN", QCStatus: "pending", DeliveryNote: "JP dubbing scheduled for 2027-01-10"},
		},
	},
}

type rightsRecord struct {
	Status       string
	WindowStart  string
	HoldbackNote string
	RightsHolder string
}

var rightsLedger = map[string]map[string]rightsRecord{
	"starfall protocol": {
		"US": {Status: "cleared", WindowStart: "2026-12-10", RightsHolder: "Northstar Pictures"},
		"DE": {Status: "cleared", WindowStart: "2026-12-12", RightsHolder: "Northstar EMEA Distribution"},
		"JP": {Status: "blocked", WindowStart: "2027-02-01", HoldbackNote: "Theatrical pay-1 exclusivity holdback active in JP until 2027-02-01", RightsHolder: "Pacific Film Partners"},
		"BR": {Status: "cleared", WindowStart: "2026-12-14", RightsHolder: "Northstar LatAm"},
	},
	"glass harbor": {
		"US": {Status: "cleared", WindowStart: "2026-12-01", RightsHolder: "Harborline Studios"},
		"UK": {Status: "cleared", WindowStart: "2026-12-05", RightsHolder: "Harborline UK Ltd"},
		"DE": {Status: "pending", WindowStart: "2026-12-28", HoldbackNote: "Music sync clearance awaiting final publisher signature", RightsHolder: "Harborline EMEA"},
		"BR": {Status: "cleared", WindowStart: "2026-12-10", RightsHolder: "Harborline LatAm"},
	},
	"velvet meridian": {
		"US": {Status: "cleared", WindowStart: "2026-12-01", RightsHolder: "Meridian Original Productions"},
		"UK": {Status: "cleared", WindowStart: "2026-12-01", RightsHolder: "Meridian Original Productions"},
		"DE": {Status: "cleared", WindowStart: "2026-12-01", RightsHolder: "Meridian Original Productions"},
		"JP": {Status: "cleared", WindowStart: "2026-12-01", RightsHolder: "Meridian Original Productions"},
	},
	"iron archipelago": {
		"US": {Status: "cleared", WindowStart: "2026-12-15", RightsHolder: "Cobalt Entertainment"},
		"BR": {Status: "cleared", WindowStart: "2026-12-18", RightsHolder: "Cobalt LatAm"},
		"JP": {Status: "blocked", WindowStart: "2027-03-01", HoldbackNote: "Local distributor window runs through 2027-02-28", RightsHolder: "Cobalt Asia"},
	},
}
