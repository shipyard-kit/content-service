package stats

import (
	"encoding/json"
	"sort"
)

// ComputeTotals aggregates daily rows into cumulative page_stats_totals rows.
// Human views are deduplicated per day via MAX(ga4, cf_rum) — never summed across sources.
// Bot totals combine AI bots (cf_ai_bot + edge_ai_md + edge_mcp) and crawlers (cf_crawler).
func ComputeTotals(daily []DailyRow, existingSince map[string]string, updatedAt string) []TotalRow {
	type dayCounts struct {
		ga4       int64
		cfRUM     int64
		cfAIBot   int64
		cfCrawler int64
		edgeAIMD  int64
		edgeMCP   int64
	}

	byPathDay := make(map[string]map[string]*dayCounts)
	for _, row := range daily {
		if row.Path == "" || row.DayUTC == "" || row.Views < 0 {
			continue
		}
		days, ok := byPathDay[row.Path]
		if !ok {
			days = make(map[string]*dayCounts)
			byPathDay[row.Path] = days
		}
		dc, ok := days[row.DayUTC]
		if !ok {
			dc = &dayCounts{}
			days[row.DayUTC] = dc
		}
		switch row.Source {
		case SourceGA4:
			dc.ga4 = row.Views
		case SourceCFRUM:
			dc.cfRUM = row.Views
		case SourceCFAIBot:
			dc.cfAIBot = row.Views
		case SourceCFCrawler:
			dc.cfCrawler = row.Views
		case SourceEdgeAIMD:
			dc.edgeAIMD = row.Views
		case SourceEdgeMCP:
			dc.edgeMCP = row.Views
		}
	}

	paths := make([]string, 0, len(byPathDay))
	for p := range byPathDay {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	totals := make([]TotalRow, 0, len(paths))
	for _, p := range paths {
		days := byPathDay[p]
		var humanTotal, aiBotTotal, crawlerTotal int64
		var bd Breakdown
		since := ""
		if prev := existingSince[p]; prev != "" {
			since = prev
		}
		for day, dc := range days {
			if since == "" || day < since {
				since = day
			}
			// Deduplicate human page views per day: never add GA4 + CF RUM.
			humanTotal += max(dc.ga4, dc.cfRUM)
			aiBotTotal += dc.cfAIBot + dc.edgeAIMD + dc.edgeMCP
			crawlerTotal += dc.cfCrawler

			bd.GA4 += dc.ga4
			bd.CFRUM += dc.cfRUM
			bd.CFAIBot += dc.cfAIBot
			bd.CFCrawler += dc.cfCrawler
			bd.EdgeAIMD += dc.edgeAIMD
			bd.EdgeMCP += dc.edgeMCP
		}
		bdBytes, _ := json.Marshal(bd)
		totals = append(totals, TotalRow{
			Path:          p,
			HumanTotal:    humanTotal,
			BotTotal:      aiBotTotal + crawlerTotal,
			AIBotTotal:    aiBotTotal,
			CrawlerTotal:  crawlerTotal,
			BreakdownJSON: string(bdBytes),
			SinceDate:     since,
			UpdatedAt:     updatedAt,
		})
	}
	return totals
}

// AggregateDailyRows merges duplicate (path, day_utc, source) buckets by summing views
// and returns deterministically sorted DailyRow slices.
func AggregateDailyRows(buckets map[DailyKey]int64, updatedAt string) []DailyRow {
	rows := make([]DailyRow, 0, len(buckets))
	for k, views := range buckets {
		if views <= 0 {
			continue
		}
		rows = append(rows, DailyRow{
			Path:      k.Path,
			DayUTC:    k.DayUTC,
			Source:    k.Source,
			Views:     views,
			UpdatedAt: updatedAt,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Path != rows[j].Path {
			return rows[i].Path < rows[j].Path
		}
		if rows[i].DayUTC != rows[j].DayUTC {
			return rows[i].DayUTC < rows[j].DayUTC
		}
		return rows[i].Source < rows[j].Source
	})
	return rows
}
