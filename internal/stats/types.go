package stats

import "errors"

// Source identifiers stored in page_stats_daily.source.
const (
	SourceGA4       = "ga4"
	SourceCFRUM     = "cf_rum"
	SourceCFAIBot   = "cf_ai_bot"
	SourceCFCrawler = "cf_crawler"
	SourceEdgeAIMD  = "edge_ai_md"
	SourceEdgeMCP   = "edge_mcp"
)

// DailyRow represents a single row in page_stats_daily.
type DailyRow struct {
	Path      string `json:"path"`
	DayUTC    string `json:"day_utc"`
	Source    string `json:"source"`
	Views     int64  `json:"views"`
	UpdatedAt string `json:"updated_at"`
}

// TotalRow represents a single row in page_stats_totals.
type TotalRow struct {
	Path          string `json:"path"`
	HumanTotal    int64  `json:"human_total"`
	BotTotal      int64  `json:"bot_total"`
	AIBotTotal    int64  `json:"ai_bot_total"`
	CrawlerTotal  int64  `json:"crawler_total"`
	BreakdownJSON string `json:"breakdown_json"`
	SinceDate     string `json:"since_date"`
	UpdatedAt     string `json:"updated_at"`
}

// Breakdown holds cumulative per-source counts for observability.
type Breakdown struct {
	GA4       int64 `json:"ga4,omitempty"`
	CFRUM     int64 `json:"cf_rum,omitempty"`
	CFAIBot   int64 `json:"cf_ai_bot,omitempty"`
	CFCrawler int64 `json:"cf_crawler,omitempty"`
	EdgeAIMD  int64 `json:"edge_ai_md,omitempty"`
	EdgeMCP   int64 `json:"edge_mcp,omitempty"`
}

// Snapshot is written when --export-snapshot is specified.
type Snapshot struct {
	GeneratedAt string     `json:"generated_at"`
	StartDate   string     `json:"start_date"`
	EndDate     string     `json:"end_date"`
	DailyCount  int        `json:"daily_count"`
	TotalCount  int        `json:"total_count"`
	Daily       []DailyRow `json:"daily"`
	Totals      []TotalRow `json:"totals"`
}

// DailyKey uniquely identifies a (path, day_utc, source) metric bucket.
type DailyKey struct {
	Path   string
	DayUTC string
	Source string
}

// ErrMissingCredentials indicates required API credentials were not configured.
var ErrMissingCredentials = errors.New("missing required credentials")
