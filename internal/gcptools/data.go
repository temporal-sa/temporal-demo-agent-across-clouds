package gcptools

import "github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/domain"

type demandRecord struct {
	DemandIndex              int
	WatchlistAdds            int
	TrailerCompletionPercent float64
	ProjectedWeek1Viewers    int
	Momentum                 string
}

// demandTable is private to gcp-worker so Audience Demand and Comparable
// Performance data stays strictly behind the GCP Task Queue boundary.
var demandTable = map[string]map[string]demandRecord{
	"starfall protocol": {
		"US": {DemandIndex: 91, WatchlistAdds: 482000, TrailerCompletionPercent: 78.4, ProjectedWeek1Viewers: 3450000, Momentum: "surging"},
		"DE": {DemandIndex: 88, WatchlistAdds: 164000, TrailerCompletionPercent: 74.9, ProjectedWeek1Viewers: 1280000, Momentum: "surging"},
		"JP": {DemandIndex: 94, WatchlistAdds: 238000, TrailerCompletionPercent: 82.1, ProjectedWeek1Viewers: 1920000, Momentum: "breakout"},
		"BR": {DemandIndex: 85, WatchlistAdds: 191000, TrailerCompletionPercent: 73.2, ProjectedWeek1Viewers: 1410000, Momentum: "strong"},
	},
	"glass harbor": {
		"US": {DemandIndex: 84, WatchlistAdds: 365000, TrailerCompletionPercent: 76.2, ProjectedWeek1Viewers: 2680000, Momentum: "strong"},
		"UK": {DemandIndex: 92, WatchlistAdds: 214000, TrailerCompletionPercent: 81.5, ProjectedWeek1Viewers: 1590000, Momentum: "breakout"},
		"DE": {DemandIndex: 76, WatchlistAdds: 92000, TrailerCompletionPercent: 68.0, ProjectedWeek1Viewers: 740000, Momentum: "steady"},
		"BR": {DemandIndex: 79, WatchlistAdds: 129000, TrailerCompletionPercent: 70.4, ProjectedWeek1Viewers: 980000, Momentum: "steady"},
	},
	"velvet meridian": {
		"US": {DemandIndex: 72, WatchlistAdds: 195000, TrailerCompletionPercent: 71.0, ProjectedWeek1Viewers: 1520000, Momentum: "steady"},
		"UK": {DemandIndex: 78, WatchlistAdds: 112000, TrailerCompletionPercent: 74.1, ProjectedWeek1Viewers: 880000, Momentum: "strong"},
		"DE": {DemandIndex: 74, WatchlistAdds: 84000, TrailerCompletionPercent: 72.6, ProjectedWeek1Viewers: 690000, Momentum: "steady"},
		"JP": {DemandIndex: 69, WatchlistAdds: 71000, TrailerCompletionPercent: 67.3, ProjectedWeek1Viewers: 580000, Momentum: "moderate"},
	},
	"iron archipelago": {
		"US": {DemandIndex: 80, WatchlistAdds: 298000, TrailerCompletionPercent: 73.8, ProjectedWeek1Viewers: 2240000, Momentum: "strong"},
		"BR": {DemandIndex: 89, WatchlistAdds: 226000, TrailerCompletionPercent: 77.9, ProjectedWeek1Viewers: 1680000, Momentum: "surging"},
		"JP": {DemandIndex: 82, WatchlistAdds: 158000, TrailerCompletionPercent: 75.0, ProjectedWeek1Viewers: 1190000, Momentum: "strong"},
	},
}

type compRecord struct {
	MedianWeek1Views int
	Comparables      []domain.ComparableTitle
}

var comparableBenchmarks = map[string]map[string]compRecord{
	"sci-fi": {
		"US": {MedianWeek1Views: 2600000, Comparables: []domain.ComparableTitle{
			{Title: "Orbital Drift", Week1Viewers: 2950000, CompletionRate: 76.0, MarketingEfficiency: "high"},
			{Title: "Helios Nine", Week1Viewers: 2250000, CompletionRate: 71.4, MarketingEfficiency: "medium"},
		}},
		"DE": {MedianWeek1Views: 920000, Comparables: []domain.ComparableTitle{
			{Title: "Orbital Drift", Week1Viewers: 1050000, CompletionRate: 73.5, MarketingEfficiency: "high"},
			{Title: "Helios Nine", Week1Viewers: 790000, CompletionRate: 68.8, MarketingEfficiency: "medium"},
		}},
		"JP": {MedianWeek1Views: 1350000, Comparables: []domain.ComparableTitle{
			{Title: "Orbital Drift", Week1Viewers: 1480000, CompletionRate: 79.2, MarketingEfficiency: "high"},
			{Title: "Kuro Signal", Week1Viewers: 1220000, CompletionRate: 77.1, MarketingEfficiency: "high"},
		}},
		"BR": {MedianWeek1Views: 1080000, Comparables: []domain.ComparableTitle{
			{Title: "Orbital Drift", Week1Viewers: 1190000, CompletionRate: 72.1, MarketingEfficiency: "high"},
			{Title: "Helios Nine", Week1Viewers: 970000, CompletionRate: 69.5, MarketingEfficiency: "medium"},
		}},
	},
	"thriller": {
		"US": {MedianWeek1Views: 2150000, Comparables: []domain.ComparableTitle{
			{Title: "Night Pier", Week1Viewers: 2420000, CompletionRate: 79.4, MarketingEfficiency: "high"},
			{Title: "Cold Meridian", Week1Viewers: 1880000, CompletionRate: 74.0, MarketingEfficiency: "medium"},
		}},
		"UK": {MedianWeek1Views: 1180000, Comparables: []domain.ComparableTitle{
			{Title: "Night Pier", Week1Viewers: 1340000, CompletionRate: 83.2, MarketingEfficiency: "high"},
			{Title: "Thames Wire", Week1Viewers: 1020000, CompletionRate: 78.6, MarketingEfficiency: "high"},
		}},
		"BR": {MedianWeek1Views: 860000, Comparables: []domain.ComparableTitle{
			{Title: "Night Pier", Week1Viewers: 940000, CompletionRate: 73.8, MarketingEfficiency: "medium"},
			{Title: "Cold Meridian", Week1Viewers: 780000, CompletionRate: 70.1, MarketingEfficiency: "medium"},
		}},
	},
	"drama": {
		"US": {MedianWeek1Views: 1400000, Comparables: []domain.ComparableTitle{
			{Title: "Autumn Ledger", Week1Viewers: 1550000, CompletionRate: 75.2, MarketingEfficiency: "medium"},
		}},
		"UK": {MedianWeek1Views: 810000, Comparables: []domain.ComparableTitle{
			{Title: "Autumn Ledger", Week1Viewers: 840000, CompletionRate: 77.9, MarketingEfficiency: "high"},
		}},
	},
	"action": {
		"BR": {MedianWeek1Views: 1320000, Comparables: []domain.ComparableTitle{
			{Title: "Red Coast", Week1Viewers: 1490000, CompletionRate: 75.5, MarketingEfficiency: "high"},
		}},
	},
}
