package stats

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func newTestHTTPClient(handler http.HandlerFunc) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			res := rec.Result()
			res.Request = req
			if res.Body == nil {
				res.Body = io.NopCloser(strings.NewReader(""))
			}
			return res, nil
		}),
	}
}

func TestNormalizerPathsAndRedirects(t *testing.T) {
	norm := NewNormalizer(map[string]string{
		"/docs/reference/old-guide/": "/docs/open-platform/new-guide/",
		"/blogs/00-global/use-cases/case_01/XWorkmate_AI-Workspace_%E4%BD%BF%E7%94%A8%E6%A1%88%E4%BE%8B-01/": "/blogs/00-global/essays/case-01/",
		"/ebooks/google-2026-70-tips/ch-01/": "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/",
		"/docs/chain-a/":                     "/docs/chain-b/",
		"/docs/chain-b/":                     "/docs/chain-final/",
	})

	cases := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{"docs zh canonical", "/docs/open-platform/overview/", "/docs/open-platform/overview/", true},
		{"docs zh no trailing slash", "/docs/open-platform/overview", "/docs/open-platform/overview/", true},
		{"docs en stays separate", "/docs/en/open-platform/overview", "/docs/en/open-platform/overview/", true},
		{"blogs zh stays separate", "/blogs/foo", "/blogs/foo/", true},
		{"blogs en stays separate", "/blogs/en/foo", "/blogs/en/foo/", true},
		{"ebooks zh stays separate", "/ebooks/my-book", "/ebooks/my-book/", true},
		{"ebooks en stays separate", "/ebooks/en/my-book", "/ebooks/en/my-book/", true},
		{"strip query and fragment", "/blogs/foo?utm_source=x#section-1", "/blogs/foo/", true},
		{"strip index.html", "/docs/foo/index.html", "/docs/foo/", true},
		{"full URL parsed", "https://xworktech.com/blogs/en/bar?ref=gh", "/blogs/en/bar/", true},
		{"collapse double slash", "//docs//foo//bar", "/docs/foo/bar/", true},
		{"exact section root", "/docs", "/docs/", true},
		{"docs zh home canonicalized", "/docs/zh/", "/docs/", true},
		{"docs zh home slashless canonicalized", "/docs/zh", "/docs/", true},
		{"blogs zh home canonicalized", "/blogs/zh/", "/blogs/", true},
		{"ebooks zh home canonicalized", "/ebooks/zh", "/ebooks/", true},
		{"docs en home stays separate", "/docs/en/", "/docs/en/", true},
		{"blogs en home stays separate", "/blogs/en", "/blogs/en/", true},
		{"ebooks en home stays separate", "/ebooks/en/", "/ebooks/en/", true},
		{"exclude dot-dot traversal", "/docs/../secret", "", false},
		{"exclude encoded dot-dot traversal", "/docs/%2e%2e/secret", "", false},
		{"exclude null byte control char", "/docs/foo\x00bar", "", false},
		{"exclude newline control char", "/blogs/foo\nbar", "", false},
		{"legacy redirect folded", "/docs/reference/old-guide", "/docs/open-platform/new-guide/", true},
		{"percent-encoded redirect folded", "/blogs/00-global/use-cases/case_01/XWorkmate_AI-Workspace_%E4%BD%BF%E7%94%A8%E6%A1%88%E4%BE%8B-01/", "/blogs/00-global/essays/case-01/", true},
		{"decoded UTF-8 redirect folded", "/blogs/00-global/use-cases/case_01/XWorkmate_AI-Workspace_使用案例-01", "/blogs/00-global/essays/case-01/", true},
		{"ebook chapter redirect folded to docs", "/ebooks/google-2026-70-tips/ch-01/", "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/", true},
		{"chained redirect resolved", "/docs/chain-a", "/docs/chain-final/", true},
		{"exclude root homepage", "/", "", false},
		{"exclude non-content path", "/pricing/", "", false},
		{"exclude stats api path", "/docs/_api/page-stats", "", false},
		{"exclude css", "/docs/assets/app.css", "", false},
		{"exclude js", "/blogs/assets/app.js", "", false},
		{"exclude png", "/blogs/img/cover.png", "", false},
		{"exclude svg", "/docs/img/logo.svg", "", false},
		{"exclude json", "/docs/index.json", "", false},
		{"exclude xml", "/blogs/sitemap.xml", "", false},
		{"exclude woff2", "/docs/fonts/inter.woff2", "", false},
		{"exclude pdf", "/ebooks/my-book/book.pdf", "", false},
		{"exclude webp", "/blogs/cover.webp", "", false},
		{"exclude ico", "/docs/favicon.ico", "", false},
		{"exclude txt", "/docs/robots.txt", "", false},
		{"exclude md", "/docs/foo/index.md", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := norm.Normalize(tc.raw)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("Normalize(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestLoadRepoRedirectsMap(t *testing.T) {
	norm, err := LoadNormalizer("../../workers/content-edge/redirects-map.json")
	if err != nil {
		t.Fatalf("LoadNormalizer failed: %v", err)
	}
	got, ok := norm.Normalize("/ebooks/google-2026-70-tips/ch-01/")
	if !ok || got != "/docs/open-platform/solutions/google-2026-70-ai-tips-and-prompts/" {
		t.Fatalf("unexpected redirect target: (%q, %v)", got, ok)
	}
}

func TestClassifyBotCategory(t *testing.T) {
	cases := []struct {
		category string
		ua       string
		want     string
	}{
		{"AI Crawler", "", SourceCFAIBot},
		{"AI Assistant", "", SourceCFAIBot},
		{"AI Search", "", SourceCFAIBot},
		{"ai crawler", "", SourceCFAIBot},
		{"Search Engine Crawler", "", SourceCFCrawler},
		{"Feed Fetcher", "", SourceCFCrawler},
		{"Page Preview", "", SourceCFCrawler},
		{"Monitoring & Analytics", "", SourceCFCrawler},
		{"", "Mozilla/5.0 (compatible; GPTBot/1.0)", SourceCFAIBot},
		{"", "ClaudeBot/1.0", SourceCFAIBot},
		{"", "PerplexityBot/1.0", SourceCFAIBot},
		{"", "Google-Extended", SourceCFAIBot},
		{"", "Mozilla/5.0 (Macintosh; Intel Mac OS X) Safari/605.1.15", ""},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := ClassifyBotCategory(tc.category, tc.ua); got != tc.want {
			t.Errorf("ClassifyBotCategory(%q, %q) = %q, want %q", tc.category, tc.ua, got, tc.want)
		}
	}
}

func TestGA4ParseAndPagination(t *testing.T) {
	norm := NewNormalizer(map[string]string{
		"/docs/old/": "/docs/new/",
	})
	raw := []byte(`{
		"rowCount": 4,
		"rows": [
			{"dimensionValues": [{"value": "20261201"}, {"value": "/docs/old"}], "metricValues": [{"value": "5"}]},
			{"dimensionValues": [{"value": "20261201"}, {"value": "/docs/new/"}], "metricValues": [{"value": "7"}]},
			{"dimensionValues": [{"value": "20261201"}, {"value": "/docs/en/new/"}], "metricValues": [{"value": "3"}]},
			{"dimensionValues": [{"value": "20261201"}, {"value": "/docs/app.css"}], "metricValues": [{"value": "99"}]}
		]
	}`)
	buckets, rowCount, err := ParseGA4ReportResponse(raw, norm)
	if err != nil {
		t.Fatalf("ParseGA4ReportResponse error: %v", err)
	}
	if rowCount != 4 {
		t.Fatalf("rowCount = %d, want 4", rowCount)
	}
	if got := buckets[DailyKey{Path: "/docs/new/", DayUTC: "2026-12-01", Source: SourceGA4}]; got != 12 {
		t.Fatalf("zh folded views = %d, want 12", got)
	}
	if got := buckets[DailyKey{Path: "/docs/en/new/", DayUTC: "2026-12-01", Source: SourceGA4}]; got != 3 {
		t.Fatalf("en views = %d, want 3", got)
	}
	if len(buckets) != 2 {
		t.Fatalf("expected 2 buckets (static asset excluded), got %d", len(buckets))
	}

	// Verify RS256 JWT auth + pagination with httptest server.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	privPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))

	var tokenCalls, reportCalls atomic.Int32
	httpClient := newTestHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			tokenCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			assertion := r.FormValue("assertion")
			if len(strings.Split(assertion, ".")) != 3 {
				t.Errorf("expected 3-part JWT assertion")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-123"})
		case strings.HasSuffix(r.URL.Path, "/properties/566401945:runReport"):
			call := reportCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer tok-123" {
				t.Errorf("unexpected auth header: %s", r.Header.Get("Authorization"))
			}
			var req ga4RunReportRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode req: %v", err)
			}
			if call == 1 {
				if req.Offset != 0 || req.Limit != 1 {
					t.Errorf("page 1 offset/limit = %d/%d, want 0/1", req.Offset, req.Limit)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"rowCount": 2,
					"rows": []map[string]any{
						{"dimensionValues": []map[string]string{{"value": "20261202"}, {"value": "/blogs/a/"}}, "metricValues": []map[string]string{{"value": "4"}}},
					},
				})
				return
			}
			if req.Offset != 1 || req.Limit != 1 {
				t.Errorf("page 2 offset/limit = %d/%d, want 1/1", req.Offset, req.Limit)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"rowCount": 2,
				"rows": []map[string]any{
					{"dimensionValues": []map[string]string{{"value": "20261202"}, {"value": "/blogs/en/a/"}}, "metricValues": []map[string]string{{"value": "9"}}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	saJSON, _ := json.Marshal(ServiceAccount{
		ClientEmail: "reader@test.iam.gserviceaccount.com",
		PrivateKey:  privPEM,
		TokenURI:    "https://oauth.test/token",
	})
	client, err := NewGA4Client("566401945", saJSON)
	if err != nil {
		t.Fatalf("NewGA4Client: %v", err)
	}
	client.HTTPClient = httpClient
	client.BaseURL = "https://ga4.test"
	client.TokenURL = "https://oauth.test/token"
	client.PageSize = 1

	got, err := client.FetchPageViews(context.Background(), "2026-12-02", "2026-12-02", norm)
	if err != nil {
		t.Fatalf("FetchPageViews: %v", err)
	}
	if tokenCalls.Load() != 1 || reportCalls.Load() != 2 {
		t.Fatalf("unexpected call counts: token=%d report=%d", tokenCalls.Load(), reportCalls.Load())
	}
	if got[DailyKey{Path: "/blogs/a/", DayUTC: "2026-12-02", Source: SourceGA4}] != 4 {
		t.Fatalf("unexpected /blogs/a/ count: %+v", got)
	}
	if got[DailyKey{Path: "/blogs/en/a/", DayUTC: "2026-12-02", Source: SourceGA4}] != 9 {
		t.Fatalf("unexpected /blogs/en/a/ count: %+v", got)
	}
}

func TestCloudflareJSONParsingAndNoUAFallback(t *testing.T) {
	norm := NewNormalizer(nil)
	rumJSON := []byte(`{
		"data": {"viewer": {"accounts": [{"rumPageloadEventsAdaptiveGroups": [
			{"count": 11, "dimensions": {"date": "2026-12-01", "requestPath": "/blogs/post-1"}},
			{"count": 4,  "dimensions": {"date": "2026-12-01", "requestPath": "/blogs/en/post-1/"}},
			{"count": 99, "dimensions": {"date": "2026-12-01", "requestPath": "/blogs/assets/style.css"}}
		]}]}}
	}`)
	rum, err := ParseCFRUMResponse(rumJSON, norm)
	if err != nil {
		t.Fatalf("ParseCFRUMResponse: %v", err)
	}
	if rum[DailyKey{Path: "/blogs/post-1/", DayUTC: "2026-12-01", Source: SourceCFRUM}] != 11 {
		t.Fatalf("unexpected zh RUM: %+v", rum)
	}
	if rum[DailyKey{Path: "/blogs/en/post-1/", DayUTC: "2026-12-01", Source: SourceCFRUM}] != 4 {
		t.Fatalf("unexpected en RUM: %+v", rum)
	}
	if len(rum) != 2 {
		t.Fatalf("expected 2 RUM buckets, got %d", len(rum))
	}

	botsJSON := []byte(`{
		"data": {"viewer": {"zones": [{"httpRequestsAdaptiveGroups": [
			{"count": 6, "dimensions": {"date": "2026-12-01", "clientRequestPath": "/docs/a", "verifiedBotCategory": "AI Crawler", "userAgent": ""}},
			{"count": 2, "dimensions": {"date": "2026-12-01", "clientRequestPath": "/docs/a/", "verifiedBotCategory": "", "userAgent": "PerplexityBot/1.0"}},
			{"count": 5, "dimensions": {"date": "2026-12-01", "clientRequestPath": "/docs/a/", "verifiedBotCategory": "Search Engine Crawler", "userAgent": ""}},
			{"count": 9, "dimensions": {"date": "2026-12-01", "clientRequestPath": "/docs/a/", "verifiedBotCategory": "", "userAgent": "Mozilla/5.0 Chrome/120"}}
		]}]}}
	}`)
	bots, err := ParseCFZoneBotsResponse(botsJSON, norm)
	if err != nil {
		t.Fatalf("ParseCFZoneBotsResponse: %v", err)
	}
	if bots[DailyKey{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceCFAIBot}] != 8 {
		t.Fatalf("unexpected ai bot count: %+v", bots)
	}
	if bots[DailyKey{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceCFCrawler}] != 5 {
		t.Fatalf("unexpected crawler count: %+v", bots)
	}

	// Verify automatic retry without userAgent when plan rejects that field.
	var calls atomic.Int32
	httpClient := newTestHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errors": []map[string]string{{"message": "unknown field \"userAgent\""}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"viewer": map[string]any{"zones": []map[string]any{
				{"httpRequestsAdaptiveGroups": []map[string]any{
					{"count": 3, "dimensions": map[string]string{"date": "2026-12-01", "clientRequestPath": "/docs/a/", "verifiedBotCategory": "AI Search"}},
				}},
			}}},
		})
	})

	client, _ := NewCloudflareClient("acct", "tok")
	client.HTTPClient = httpClient
	client.GraphQLURL = "https://cf.test/graphql"
	got, err := client.FetchZoneBots(context.Background(), []string{"zone-1"}, "2026-12-01", "2026-12-01", norm)
	if err != nil {
		t.Fatalf("FetchZoneBots fallback failed: %v", err)
	}
	if calls.Load() != 2 || got[DailyKey{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceCFAIBot}] != 3 {
		t.Fatalf("expected fallback retry to succeed with 3, calls=%d got=%+v", calls.Load(), got)
	}
}

func TestClampCloudflareRetentionWindow(t *testing.T) {
	clampedStart, clamped, err := ClampCloudflareStart("2025-01-01", "2026-12-31")
	if err != nil {
		t.Fatalf("ClampCloudflareStart: %v", err)
	}
	if !clamped || clampedStart != "2026-12-02" {
		t.Fatalf("got (%q, %v), want (\"2026-12-02\", true)", clampedStart, clamped)
	}
	days, err := enumerateDays("2025-01-01", "2026-12-31")
	if err != nil {
		t.Fatalf("enumerateDays: %v", err)
	}
	if len(days) != 30 {
		t.Fatalf("len(days) = %d, want 30", len(days))
	}
	if days[0].Format("2006-01-02") != "2026-12-02" || days[len(days)-1].Format("2006-01-02") != "2026-12-31" {
		t.Fatalf("unexpected clamped range: %s..%s", days[0].Format("2006-01-02"), days[len(days)-1].Format("2006-01-02"))
	}

	// Short range within retention window must remain unchanged.
	shortStart, shortClamped, err := ClampCloudflareStart("2026-12-25", "2026-12-31")
	if err != nil {
		t.Fatalf("ClampCloudflareStart short: %v", err)
	}
	if shortClamped || shortStart != "2026-12-25" {
		t.Fatalf("got (%q, %v), want (\"2026-12-25\", false)", shortStart, shortClamped)
	}

	// Verify FetchRUM honors the clamp and issues exactly 30 daily queries (not 730).
	var rumCalls atomic.Int32
	httpClient := newTestHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		rumCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"viewer": map[string]any{"accounts": []map[string]any{
				{"rumPageloadEventsAdaptiveGroups": []any{}},
			}}},
		})
	})
	client, _ := NewCloudflareClient("acct", "tok")
	client.HTTPClient = httpClient
	client.GraphQLURL = "https://cf.test/graphql"
	if _, err := client.FetchRUM(context.Background(), []string{"site-tag-1"}, "2025-01-01", "2026-12-31", NewNormalizer(nil)); err != nil {
		t.Fatalf("FetchRUM clamped: %v", err)
	}
	if rumCalls.Load() != 30 {
		t.Fatalf("expected 30 clamped daily RUM queries, got %d", rumCalls.Load())
	}
}

func TestComputeTotalsDedupAndIdempotency(t *testing.T) {
	daily := []DailyRow{
		// Day 1: GA4=10, CF_RUM=14 -> MAX = 14 (NOT 24!)
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceGA4, Views: 10},
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceCFRUM, Views: 14},
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceCFAIBot, Views: 3},
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceEdgeAIMD, Views: 2},
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceEdgeMCP, Views: 1},
		{Path: "/blogs/post/", DayUTC: "2026-12-01", Source: SourceCFCrawler, Views: 4},
		// Day 2: GA4=20, CF_RUM=12 -> MAX = 20 (NOT 32!)
		{Path: "/blogs/post/", DayUTC: "2026-12-02", Source: SourceGA4, Views: 20},
		{Path: "/blogs/post/", DayUTC: "2026-12-02", Source: SourceCFRUM, Views: 12},
		{Path: "/blogs/post/", DayUTC: "2026-12-02", Source: SourceCFAIBot, Views: 5},
		// EN page stays strictly independent
		{Path: "/blogs/en/post/", DayUTC: "2026-12-01", Source: SourceGA4, Views: 8},
		{Path: "/blogs/en/post/", DayUTC: "2026-12-01", Source: SourceCFCrawler, Views: 2},
	}

	first := ComputeTotals(daily, nil, "2026-12-02T00:00:00Z")
	second := ComputeTotals(daily, nil, "2026-12-02T00:00:00Z")

	if len(first) != 2 {
		t.Fatalf("expected 2 totals rows, got %d", len(first))
	}
	en := first[0]
	zh := first[1]
	if en.Path != "/blogs/en/post/" || en.HumanTotal != 8 || en.BotTotal != 2 || en.CrawlerTotal != 2 || en.AIBotTotal != 0 {
		t.Fatalf("unexpected EN total: %+v", en)
	}
	// ZH human = MAX(10,14) + MAX(20,12) = 14 + 20 = 34
	// ZH ai_bot = (3+2+1) + 5 = 11
	// ZH crawler = 4
	// ZH bot = 15
	if zh.Path != "/blogs/post/" || zh.HumanTotal != 34 || zh.AIBotTotal != 11 || zh.CrawlerTotal != 4 || zh.BotTotal != 15 || zh.SinceDate != "2026-12-01" {
		t.Fatalf("unexpected ZH total: %+v", zh)
	}
	if first[0] != second[0] || first[1] != second[1] {
		t.Fatalf("ComputeTotals is not idempotent: %+v vs %+v", first, second)
	}
}

func TestD1ClientBatchingAndIdempotentDoubleRun(t *testing.T) {
	store := make(map[DailyKey]DailyRow)
	totalsStore := make(map[string]TotalRow)
	var queryCount atomic.Int32

	httpClient := newTestHTTPClient(func(w http.ResponseWriter, r *http.Request) {
		queryCount.Add(1)
		if !strings.Contains(r.URL.Path, "/client/v4/accounts/acct-1/d1/database/db-1/query") {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		var req d1QueryRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode D1 req: %v", err)
		}
		if len(req.Params) > 100 {
			t.Errorf("D1 param limit exceeded: %d > 100", len(req.Params))
		}
		switch {
		case strings.HasPrefix(req.SQL, "INSERT INTO page_stats_daily"):
			for i := 0; i < len(req.Params); i += 5 {
				row := DailyRow{
					Path:      req.Params[i].(string),
					DayUTC:    req.Params[i+1].(string),
					Source:    req.Params[i+2].(string),
					Views:     int64(req.Params[i+3].(float64)),
					UpdatedAt: req.Params[i+4].(string),
				}
				store[DailyKey{Path: row.Path, DayUTC: row.DayUTC, Source: row.Source}] = row
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]any{{"success": true, "results": []any{}}}})
		case strings.HasPrefix(req.SQL, "SELECT path, day_utc, source, views, updated_at FROM page_stats_daily"):
			want := make(map[string]bool)
			for _, p := range req.Params {
				want[p.(string)] = true
			}
			var rows []DailyRow
			for _, v := range store {
				if len(want) == 0 || want[v.Path] {
					rows = append(rows, v)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]any{{"success": true, "results": rows}}})
		case strings.HasPrefix(req.SQL, "INSERT INTO page_stats_totals"):
			for i := 0; i < len(req.Params); i += 8 {
				row := TotalRow{
					Path:          req.Params[i].(string),
					HumanTotal:    int64(req.Params[i+1].(float64)),
					BotTotal:      int64(req.Params[i+2].(float64)),
					AIBotTotal:    int64(req.Params[i+3].(float64)),
					CrawlerTotal:  int64(req.Params[i+4].(float64)),
					BreakdownJSON: req.Params[i+5].(string),
					SinceDate:     req.Params[i+6].(string),
					UpdatedAt:     req.Params[i+7].(string),
				}
				totalsStore[row.Path] = row
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []map[string]any{{"success": true, "results": []any{}}}})
		default:
			t.Errorf("unexpected SQL: %s", req.SQL)
		}
	})

	// Seed an edge_ai_md row written by the Cloudflare Worker.
	store[DailyKey{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceEdgeAIMD}] = DailyRow{
		Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceEdgeAIMD, Views: 3, UpdatedAt: "2026-12-01T10:00:00Z",
	}

	d1, err := NewD1Client("acct-1", "db-1", "tok-1")
	if err != nil {
		t.Fatalf("NewD1Client: %v", err)
	}
	d1.HTTPClient = httpClient
	d1.BaseURL = "https://cf.test"

	batch := []DailyRow{
		{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceGA4, Views: 10, UpdatedAt: "2026-12-01T12:00:00Z"},
		{Path: "/docs/a/", DayUTC: "2026-12-01", Source: SourceCFRUM, Views: 15, UpdatedAt: "2026-12-01T12:00:00Z"},
	}
	// Run twice to prove idempotency and preservation of edge_ai_md.
	for range 2 {
		if err := d1.UpsertDaily(context.Background(), batch); err != nil {
			t.Fatalf("UpsertDaily: %v", err)
		}
		history, err := d1.ReadDailyForPaths(context.Background(), []string{"/docs/a/"})
		if err != nil {
			t.Fatalf("ReadDailyForPaths: %v", err)
		}
		totals := ComputeTotals(history, nil, "2026-12-01T12:00:00Z")
		if err := d1.UpsertTotals(context.Background(), totals); err != nil {
			t.Fatalf("UpsertTotals: %v", err)
		}
	}

	got := totalsStore["/docs/a/"]
	if got.HumanTotal != 15 || got.AIBotTotal != 3 || got.BotTotal != 3 {
		t.Fatalf("unexpected totals after double run: %+v", got)
	}
	if queryCount.Load() != 6 {
		t.Fatalf("expected 6 queries across 2 runs, got %d", queryCount.Load())
	}
}
