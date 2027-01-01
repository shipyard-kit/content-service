package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"docs.svc.plus/internal/stats"
)

type config struct {
	backfillFrom   string
	days           int
	redirectsMap   string
	dryRun         bool
	recomputeAll   bool
	exportSnapshot string
	appDownloads   bool
	skipPageStats  bool
}

func main() {
	var cfg config
	flag.StringVar(&cfg.backfillFrom, "backfill-from", "", "Backfill start date in YYYY-MM-DD (UTC); overrides default incremental window")
	flag.IntVar(&cfg.days, "days", 3, "Incremental window length in days ending today UTC (default 3 => [T-2, T])")
	flag.StringVar(&cfg.redirectsMap, "redirects-map", "workers/content-edge/redirects-map.json", "Path to redirects-map.json (read-only)")
	flag.BoolVar(&cfg.dryRun, "dry-run", false, "Fetch and compute totals without writing to Cloudflare D1")
	flag.BoolVar(&cfg.recomputeAll, "recompute-all", false, "Recompute page_stats_totals for all paths stored in D1")
	flag.StringVar(&cfg.exportSnapshot, "export-snapshot", "", "Optional output path for JSON snapshot of daily and totals rows")
	flag.BoolVar(&cfg.appDownloads, "app-downloads", strings.EqualFold(os.Getenv("SYNC_APP_DOWNLOADS"), "true"), "Sync cumulative app download stats (CF CDN + Aliyun CDN + GitHub Releases + reserved stores)")
	flag.BoolVar(&cfg.skipPageStats, "skip-page-stats", false, "Skip page view stats sync (useful when running app downloads only)")
	flag.Parse()

	if err := run(context.Background(), cfg); err != nil {
		log.Fatalf("stats-sync failed: %v", err)
	}
}

func run(ctx context.Context, cfg config) error {
	now := time.Now().UTC()
	startDate, endDate, err := resolveDateRange(now, cfg.backfillFrom, cfg.days)
	if err != nil {
		return err
	}
	updatedAt := now.Format(time.RFC3339)
	log.Printf("stats-sync window=%s..%s dry_run=%t recompute_all=%t app_downloads=%t skip_page_stats=%t",
		startDate, endDate, cfg.dryRun, cfg.recomputeAll, cfg.appDownloads, cfg.skipPageStats)

	if !cfg.skipPageStats {
		norm, err := stats.LoadNormalizer(cfg.redirectsMap)
		if err != nil {
			return err
		}

		merged := make(map[stats.DailyKey]int64)
		if err := collectGA4(ctx, startDate, endDate, norm, merged); err != nil {
			return err
		}
		if err := collectCloudflare(ctx, startDate, endDate, norm, merged); err != nil {
			return err
		}

		dailyRows := stats.AggregateDailyRows(merged, updatedAt)
		affectedPaths := collectUniquePaths(dailyRows)
		log.Printf("collected daily_rows=%d unique_paths=%d", len(dailyRows), len(affectedPaths))

		var totals []stats.TotalRow
		if cfg.dryRun {
			totals = stats.ComputeTotals(dailyRows, nil, updatedAt)
			log.Printf("dry-run computed totals=%d (skipping D1 writes)", len(totals))
		} else {
			totals, err = syncToD1(ctx, dailyRows, affectedPaths, cfg.recomputeAll, updatedAt)
			if err != nil {
				return err
			}
			log.Printf("synced D1 daily_rows=%d totals_rows=%d", len(dailyRows), len(totals))
		}

		if cfg.exportSnapshot != "" {
			if err := writeSnapshot(cfg.exportSnapshot, updatedAt, startDate, endDate, dailyRows, totals); err != nil {
				return err
			}
			log.Printf("exported snapshot path=%s daily=%d totals=%d", cfg.exportSnapshot, len(dailyRows), len(totals))
		}
	}

	if cfg.appDownloads {
		if err := runAppDownloads(ctx, startDate, endDate, cfg.dryRun, updatedAt); err != nil {
			return err
		}
	}
	return nil
}

const defaultAppGitHubRepos = "xconnect=shipyard-products/xconnect-app,xworkmate=shipyard-products/xworkmate-app,xconnect-one=shipyard-products/xconnect-one"

func runAppDownloads(ctx context.Context, startDate, endDate string, dryRun bool, updatedAt string) error {
	merged := make(map[stats.AppDownloadDailyKey]int64)

	// 1) Cloudflare CDN downloads (dl.xworktech.com + legacy dl.svc.plus)
	cfAccountID := strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID"))
	cfToken := strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN"))
	cfTargets := stats.ParseCFDownloadHosts(os.Getenv("CLOUDFLARE_DL_HOSTS"))
	if len(cfTargets) > 0 && cfAccountID != "" && cfToken != "" {
		cfClient, err := stats.NewCloudflareClient(cfAccountID, cfToken)
		if err != nil {
			return err
		}
		rows, err := cfClient.FetchDownloads(ctx, cfTargets, startDate, endDate)
		if err != nil {
			return err
		}
		for k, v := range rows {
			merged[k] += v
		}
		log.Printf("collected app_downloads CF hosts=%d buckets=%d", len(cfTargets), len(rows))
	} else {
		log.Printf("skipping app_downloads CF collector: CLOUDFLARE_DL_HOSTS or Cloudflare credentials not set")
	}

	// 2) Aliyun CDN downloads (cn-dl.xworktech.com + legacy cn-dl.svc.plus)
	aliKeyID := strings.TrimSpace(os.Getenv("ALICLOUD_ACCESS_KEY_ID"))
	aliSecret := strings.TrimSpace(os.Getenv("ALICLOUD_ACCESS_KEY_SECRET"))
	aliDomains := splitCSV(os.Getenv("ALIYUN_CDN_DL_DOMAINS"))
	if len(aliDomains) > 0 && aliKeyID != "" && aliSecret != "" {
		aliClient, err := stats.NewAliyunCDNClient(aliKeyID, aliSecret)
		if err != nil {
			return err
		}
		rows, err := aliClient.FetchDownloads(ctx, aliDomains, startDate, endDate)
		if err != nil {
			return err
		}
		for k, v := range rows {
			merged[k] += v
		}
		log.Printf("collected app_downloads Aliyun domains=%d buckets=%d", len(aliDomains), len(rows))
	} else {
		log.Printf("skipping app_downloads Aliyun collector: ALICLOUD_ACCESS_KEY_ID/SECRET or ALIYUN_CDN_DL_DOMAINS not set")
	}

	// 3) GitHub Releases lifetime installer download counts (day_utc='cumulative')
	reposRaw := strings.TrimSpace(os.Getenv("APP_GITHUB_REPOS"))
	if reposRaw == "" {
		reposRaw = defaultAppGitHubRepos
	}
	repoMap := stats.ParseAppGitHubRepos(reposRaw)
	if len(repoMap) > 0 {
		ghClient := stats.NewGitHubReleasesClient(os.Getenv("GITHUB_TOKEN"))
		rows, err := ghClient.FetchDownloads(ctx, repoMap)
		if err != nil {
			return err
		}
		for k, v := range rows {
			merged[k] = v
		}
		log.Printf("collected app_downloads GitHub repos=%d apps=%d", len(repoMap), len(rows))
	}

	// 4) Reserved store fetchers (gracefully skipped until credentials are added)
	for _, f := range stats.NewReservedStoreFetchers() {
		if !f.Configured() {
			log.Printf("skipping app_downloads store=%s (reserved, credentials not configured)", f.Name())
			continue
		}
		rows, err := f.Fetch(ctx, startDate, endDate)
		if err != nil {
			return err
		}
		for k, v := range rows {
			merged[k] += v
		}
	}

	dailyRows := stats.AggregateAppDownloadDailyRows(merged, updatedAt)
	if dryRun {
		totals := stats.ComputeAppDownloadTotals(dailyRows, updatedAt)
		for _, t := range totals {
			log.Printf("dry-run app=%s total=%d direct=%d store=%d breakdown=%s", t.AppID, t.Total, t.DirectTotal, t.StoreTotal, t.BreakdownJSON)
		}
		return nil
	}

	d1, err := stats.NewD1Client(cfAccountID, os.Getenv("CLOUDFLARE_D1_DATABASE_ID"), cfToken)
	if err != nil {
		return err
	}
	if len(dailyRows) > 0 {
		if err := d1.UpsertAppDownloadDaily(ctx, dailyRows); err != nil {
			return err
		}
	}
	history, err := d1.LoadAppDownloadDaily(ctx)
	if err != nil {
		return err
	}
	totals := stats.ComputeAppDownloadTotals(history, updatedAt)
	if len(totals) > 0 {
		if err := d1.UpsertAppDownloadTotals(ctx, totals); err != nil {
			return err
		}
	}
	for _, t := range totals {
		log.Printf("synced app=%s total=%d direct=%d store=%d breakdown=%s", t.AppID, t.Total, t.DirectTotal, t.StoreTotal, t.BreakdownJSON)
	}
	return nil
}

func resolveDateRange(now time.Time, backfillFrom string, days int) (string, string, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	endDate := today.Format("2006-01-02")
	if strings.TrimSpace(backfillFrom) != "" {
		start, err := time.Parse("2006-01-02", strings.TrimSpace(backfillFrom))
		if err != nil {
			return "", "", fmt.Errorf("invalid --backfill-from %q (expected YYYY-MM-DD): %w", backfillFrom, err)
		}
		if start.After(today) {
			return "", "", fmt.Errorf("--backfill-from %s is in the future (today UTC is %s)", backfillFrom, endDate)
		}
		return start.Format("2006-01-02"), endDate, nil
	}
	if days < 1 {
		days = 1
	}
	startDate := today.AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	return startDate, endDate, nil
}

func collectGA4(ctx context.Context, startDate, endDate string, norm *stats.Normalizer, dst map[stats.DailyKey]int64) error {
	saJSON := []byte(strings.TrimSpace(os.Getenv("GA4_SERVICE_ACCOUNT_JSON")))
	if len(saJSON) == 0 {
		if saFile := strings.TrimSpace(os.Getenv("GA4_SERVICE_ACCOUNT_FILE")); saFile != "" {
			data, err := os.ReadFile(saFile)
			if err != nil {
				return fmt.Errorf("read GA4_SERVICE_ACCOUNT_FILE: %w", err)
			}
			saJSON = data
		}
	}
	if len(saJSON) == 0 {
		log.Printf("skipping GA4 collector: GA4_SERVICE_ACCOUNT_JSON not set")
		return nil
	}
	propertyID := strings.TrimSpace(os.Getenv("GA4_PROPERTY_ID"))
	if propertyID == "" {
		propertyID = "566401945"
	}
	client, err := stats.NewGA4Client(propertyID, saJSON)
	if err != nil {
		return err
	}
	rows, err := client.FetchPageViews(ctx, startDate, endDate, norm)
	if err != nil {
		return err
	}
	for k, v := range rows {
		dst[k] += v
	}
	log.Printf("collected GA4 property=%s buckets=%d", propertyID, len(rows))
	return nil
}

func collectCloudflare(ctx context.Context, startDate, endDate string, norm *stats.Normalizer, dst map[stats.DailyKey]int64) error {
	accountID := strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID"))
	apiToken := strings.TrimSpace(os.Getenv("CLOUDFLARE_API_TOKEN"))
	siteTags := splitCSV(os.Getenv("CLOUDFLARE_SITE_TAGS"))
	zoneIDs := splitCSV(os.Getenv("CLOUDFLARE_ZONE_IDS"))

	if len(siteTags) == 0 && len(zoneIDs) == 0 {
		log.Printf("skipping Cloudflare collectors: CLOUDFLARE_SITE_TAGS and CLOUDFLARE_ZONE_IDS not set")
		return nil
	}
	if accountID == "" || apiToken == "" {
		log.Printf("skipping Cloudflare collectors: CLOUDFLARE_ACCOUNT_ID or CLOUDFLARE_API_TOKEN not set")
		return nil
	}
	client, err := stats.NewCloudflareClient(accountID, apiToken)
	if err != nil {
		return err
	}
	cfStart, clamped, err := stats.ClampCloudflareStart(startDate, endDate)
	if err != nil {
		return err
	}
	if clamped {
		log.Printf("clamping Cloudflare window from %s..%s to %s..%s (30-day retention cap; GA4 uses full range)", startDate, endDate, cfStart, endDate)
	}
	if len(siteTags) > 0 {
		rumRows, err := client.FetchRUM(ctx, siteTags, cfStart, endDate, norm)
		if err != nil {
			return err
		}
		for k, v := range rumRows {
			dst[k] += v
		}
		log.Printf("collected CF RUM site_tags=%d buckets=%d", len(siteTags), len(rumRows))
	}
	if len(zoneIDs) > 0 {
		botRows, err := client.FetchZoneBots(ctx, zoneIDs, cfStart, endDate, norm)
		if err != nil {
			return err
		}
		for k, v := range botRows {
			dst[k] += v
		}
		log.Printf("collected CF Zone bots zones=%d buckets=%d", len(zoneIDs), len(botRows))
	}
	return nil
}

func syncToD1(ctx context.Context, dailyRows []stats.DailyRow, affectedPaths []string, recomputeAll bool, updatedAt string) ([]stats.TotalRow, error) {
	d1, err := stats.NewD1Client(
		os.Getenv("CLOUDFLARE_ACCOUNT_ID"),
		os.Getenv("CLOUDFLARE_D1_DATABASE_ID"),
		os.Getenv("CLOUDFLARE_API_TOKEN"),
	)
	if err != nil {
		return nil, err
	}
	if len(dailyRows) > 0 {
		if err := d1.UpsertDaily(ctx, dailyRows); err != nil {
			return nil, err
		}
	}

	var history []stats.DailyRow
	if recomputeAll {
		history, err = d1.ReadAllDaily(ctx)
	} else if len(affectedPaths) > 0 {
		history, err = d1.ReadDailyForPaths(ctx, affectedPaths)
	}
	if err != nil {
		return nil, err
	}

	totals := stats.ComputeTotals(history, nil, updatedAt)
	if len(totals) > 0 {
		if err := d1.UpsertTotals(ctx, totals); err != nil {
			return nil, err
		}
	}
	return totals, nil
}

func collectUniquePaths(rows []stats.DailyRow) []string {
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		seen[r.Path] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func writeSnapshot(path, generatedAt, startDate, endDate string, daily []stats.DailyRow, totals []stats.TotalRow) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	snap := stats.Snapshot{
		GeneratedAt: generatedAt,
		StartDate:   startDate,
		EndDate:     endDate,
		DailyCount:  len(daily),
		TotalCount:  len(totals),
		Daily:       daily,
		Totals:      totals,
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
