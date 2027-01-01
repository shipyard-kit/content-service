package stats

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// App download source identifiers stored in app_downloads_daily.source.
const (
	AppSourceCFDL       = "cf_dl"
	AppSourceCNCDN      = "cn_cdn"
	AppSourceGHRelease  = "gh_release"
	AppSourceAppStore   = "app_store"
	AppSourceTestFlight = "testflight"
	AppSourceGooglePlay = "google_play"
	AppSourceMSStore    = "ms_store"

	// CumulativeDaySentinel stores lifetime snapshot counts (such as GitHub Releases)
	// so ON CONFLICT DO UPDATE replaces instead of double-counting.
	CumulativeDaySentinel = "cumulative"
	defaultAliyunCDNURL   = "https://cdn.aliyuncs.com/"
	defaultGitHubAPIBase  = "https://api.github.com"
)

// AppDownloadDailyKey uniquely identifies an (app_id, day_utc, source) bucket.
type AppDownloadDailyKey struct {
	AppID  string
	DayUTC string
	Source string
}

// AppDownloadDailyRow represents a row in app_downloads_daily.
type AppDownloadDailyRow struct {
	AppID     string `json:"app_id"`
	DayUTC    string `json:"day_utc"`
	Source    string `json:"source"`
	Downloads int64  `json:"downloads"`
	UpdatedAt string `json:"updated_at"`
}

// AppDownloadBreakdown stores per-channel cumulative counts.
type AppDownloadBreakdown struct {
	CFDirect       int64 `json:"cfDirect"`
	CNDirect       int64 `json:"cnDirect"`
	GitHubReleases int64 `json:"githubReleases"`
	AppStore       int64 `json:"appStore"`
	TestFlight     int64 `json:"testFlight,omitempty"`
	GooglePlay     int64 `json:"googlePlay"`
	MSStore        int64 `json:"msStore"`
}

// AppDownloadTotalRow represents a row in app_downloads_totals.
type AppDownloadTotalRow struct {
	AppID         string `json:"app_id"`
	Total         int64  `json:"total"`
	DirectTotal   int64  `json:"direct_total"`
	StoreTotal    int64  `json:"store_total"`
	BreakdownJSON string `json:"breakdown_json"`
	SinceDate     string `json:"since_date"`
	UpdatedAt     string `json:"updated_at"`
}

// AppDownloadFetcher is the shared interface for direct and reserved store collectors.
type AppDownloadFetcher interface {
	Name() string
	Configured() bool
	Fetch(ctx context.Context, startDate, endDate string) (map[AppDownloadDailyKey]int64, error)
}

var installerExtensions = []string{
	".tar.gz",
	".appimage",
	".msix",
	".dmg",
	".pkg",
	".msi",
	".exe",
	".deb",
	".rpm",
	".apk",
	".ipa",
	".zip",
	".tgz",
}

var excludedAssetSuffixes = []string{
	".json",
	".txt",
	".sha256",
	".sig",
	".asc",
	".yml",
	".yaml",
	".md",
}

// NormalizeAppID canonicalizes product aliases to stable app IDs.
func NormalizeAppID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "xconnect-app":
		return "xconnect"
	case "xworkmate-app":
		return "xworkmate"
	default:
		return s
	}
}

// ExtractAppDownloadFromPath classifies a download URL or path under /releases/<app>/<tag>/<filename>.
// Metadata files (.json, .txt, .sha256, SHA256SUMS, etc.) are rejected.
func ExtractAppDownloadFromPath(urlOrPath string) (string, bool) {
	p := strings.TrimSpace(urlOrPath)
	if p == "" {
		return "", false
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		parsed, err := url.Parse(p)
		if err != nil {
			return "", false
		}
		p = parsed.Path
	}
	if idx := strings.IndexAny(p, "?#"); idx >= 0 {
		p = p[:idx]
	}
	if decoded, err := url.PathUnescape(p); err == nil {
		p = decoded
	}
	if !strings.HasPrefix(p, "/releases/") {
		return "", false
	}
	trimmed := strings.TrimPrefix(p, "/releases/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 3 {
		return "", false
	}
	appID := NormalizeAppID(parts[0])
	if appID == "" || strings.HasPrefix(appID, "_") {
		return "", false
	}
	filename := strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
	if filename == "" || strings.Contains(filename, "sha256sums") {
		return "", false
	}
	for _, bad := range excludedAssetSuffixes {
		if strings.HasSuffix(filename, bad) {
			return "", false
		}
	}
	if !IsInstallerAssetName(filename) {
		return "", false
	}
	return appID, true
}

// IsInstallerAssetName reports whether a release asset filename is an end-user installer or archive.
func IsInstallerAssetName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" || strings.Contains(lower, "sha256sums") {
		return false
	}
	for _, bad := range excludedAssetSuffixes {
		if strings.HasSuffix(lower, bad) {
			return false
		}
	}
	for _, ext := range installerExtensions {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// CFDownloadTarget pairs a download hostname with its Cloudflare Zone ID.
type CFDownloadTarget struct {
	Host   string
	ZoneID string
}

// ParseCFDownloadHosts parses "dl.xworktech.com:<zoneId>,dl.svc.plus:<zoneId>".
func ParseCFDownloadHosts(raw string) []CFDownloadTarget {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []CFDownloadTarget
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, ":", 2)
		if len(kv) != 2 {
			continue
		}
		host := strings.TrimSpace(kv[0])
		zone := strings.TrimSpace(kv[1])
		if host != "" && zone != "" {
			out = append(out, CFDownloadTarget{Host: host, ZoneID: zone})
		}
	}
	return out
}

const cfDownloadsQuery = `query($zoneId: String!, $host: String!, $start: DateTime!, $end: DateTime!, $limit: Int!) {
  viewer {
    zones(filter: {zoneTag: $zoneId}) {
      httpRequestsAdaptiveGroups(
        filter: {
          datetime_geq: $start,
          datetime_lt: $end,
          clientRequestHTTPHost: $host,
          edgeResponseStatus: 200,
          verifiedBotCategory: ""
        }
        limit: $limit
        orderBy: [date_ASC]
      ) {
        count
        dimensions {
          date
          clientRequestPath
        }
      }
    }
  }
}`

type cfDownloadsResponse struct {
	Data struct {
		Viewer struct {
			Zones []struct {
				Requests []struct {
					Count      int64 `json:"count"`
					Dimensions struct {
						Date              string `json:"date"`
						ClientRequestPath string `json:"clientRequestPath"`
					} `json:"dimensions"`
				} `json:"httpRequestsAdaptiveGroups"`
			} `json:"zones"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []cfGraphQLError `json:"errors"`
}

// FetchDownloads queries Cloudflare GraphQL for HTTP 200 non-bot installer downloads on the specified host/zone pairs.
func (c *CloudflareClient) FetchDownloads(ctx context.Context, targets []CFDownloadTarget, startDate, endDate string) (map[AppDownloadDailyKey]int64, error) {
	buckets := make(map[AppDownloadDailyKey]int64)
	if len(targets) == 0 {
		return buckets, nil
	}
	cfStart, _, err := ClampCloudflareStart(startDate, endDate)
	if err != nil {
		return nil, err
	}
	startTime, err := time.Parse("2006-01-02", cfStart)
	if err != nil {
		return nil, err
	}
	endTime, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil, err
	}

	for _, t := range targets {
		for day := startTime; !day.After(endTime); day = day.AddDate(0, 0, 1) {
			nextDay := day.AddDate(0, 0, 1)
			vars := map[string]any{
				"zoneId": t.ZoneID,
				"host":   t.Host,
				"start":  day.Format("2006-01-02T00:00:00Z"),
				"end":    nextDay.Format("2006-01-02T00:00:00Z"),
				"limit":  cfGraphQLLimit,
			}
			body, err := c.doGraphQL(ctx, cfDownloadsQuery, vars)
			if err != nil {
				return nil, fmt.Errorf("CF downloads host=%s day=%s: %w", t.Host, day.Format("2006-01-02"), err)
			}
			if err := mergeCFDownloadsResponse(body, buckets); err != nil {
				return nil, fmt.Errorf("CF downloads host=%s day=%s: %w", t.Host, day.Format("2006-01-02"), err)
			}
		}
	}
	return buckets, nil
}

// ParseCFDownloadsResponse parses a Cloudflare downloads GraphQL response into daily app buckets.
func ParseCFDownloadsResponse(data []byte) (map[AppDownloadDailyKey]int64, error) {
	buckets := make(map[AppDownloadDailyKey]int64)
	if err := mergeCFDownloadsResponse(data, buckets); err != nil {
		return nil, err
	}
	return buckets, nil
}

func mergeCFDownloadsResponse(data []byte, buckets map[AppDownloadDailyKey]int64) error {
	var resp cfDownloadsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return errors.New(formatGraphQLErrors(resp.Errors))
	}
	for _, z := range resp.Data.Viewer.Zones {
		for _, item := range z.Requests {
			if item.Count <= 0 {
				continue
			}
			day := strings.TrimSpace(item.Dimensions.Date)
			if day == "" {
				continue
			}
			appID, ok := ExtractAppDownloadFromPath(item.Dimensions.ClientRequestPath)
			if !ok {
				continue
			}
			buckets[AppDownloadDailyKey{AppID: appID, DayUTC: day, Source: AppSourceCFDL}] += item.Count
		}
	}
	return nil
}

// AliyunCDNClient queries Aliyun CDN DescribeDomainTopUrlVisit using pure stdlib RPC signing (HMAC-SHA1).
type AliyunCDNClient struct {
	AccessKeyID     string
	AccessKeySecret string
	BaseURL         string
	HTTPClient      *http.Client
	Now             func() time.Time
}

// NewAliyunCDNClient creates a new AliyunCDNClient.
func NewAliyunCDNClient(accessKeyID, accessKeySecret string) (*AliyunCDNClient, error) {
	accessKeyID = strings.TrimSpace(accessKeyID)
	accessKeySecret = strings.TrimSpace(accessKeySecret)
	if accessKeyID == "" || accessKeySecret == "" {
		return nil, fmt.Errorf("%w: ALICLOUD_ACCESS_KEY_ID and ALICLOUD_ACCESS_KEY_SECRET are required", ErrMissingCredentials)
	}
	return &AliyunCDNClient{
		AccessKeyID:     accessKeyID,
		AccessKeySecret: accessKeySecret,
		BaseURL:         defaultAliyunCDNURL,
		HTTPClient:      &http.Client{Timeout: 30 * time.Second},
		Now:             func() time.Time { return time.Now().UTC() },
	}, nil
}

// AliyunRPCEncode encodes a string per Aliyun OpenAPI RPC signature rules (RFC 3986 with ~ unescaped).
func aliyunPercentEncode(s string) string {
	esc := url.QueryEscape(s)
	esc = strings.ReplaceAll(esc, "+", "%20")
	esc = strings.ReplaceAll(esc, "*", "%2A")
	esc = strings.ReplaceAll(esc, "%7E", "~")
	return esc
}

func signAliyunRPC(method string, params map[string]string, accessKeySecret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = aliyunPercentEncode(k) + "=" + aliyunPercentEncode(params[k])
	}
	canonical := strings.Join(parts, "&")
	stringToSign := method + "&" + aliyunPercentEncode("/") + "&" + aliyunPercentEncode(canonical)
	mac := hmac.New(sha1.New, []byte(accessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func randomNonce() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(b[:])
}

type aliyunTopUrlVisitResponse struct {
	Url200List struct {
		UrlList []struct {
			UrlDetail string          `json:"UrlDetail"`
			VisitData json.RawMessage `json:"VisitData"`
		} `json:"UrlList"`
	} `json:"Url200List"`
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

func parseJSONInt64(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, "\"")
	if s == "" || s == "null" {
		return 0
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		return v
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f > 0 {
		return int64(f)
	}
	return 0
}

// ParseAliyunTopUrlVisit parses DescribeDomainTopUrlVisit JSON for a single UTC day.
func ParseAliyunTopUrlVisit(data []byte, dayUTC string) (map[AppDownloadDailyKey]int64, error) {
	buckets := make(map[AppDownloadDailyKey]int64)
	if err := mergeAliyunTopUrlVisit(data, dayUTC, buckets); err != nil {
		return nil, err
	}
	return buckets, nil
}

func mergeAliyunTopUrlVisit(data []byte, dayUTC string, buckets map[AppDownloadDailyKey]int64) error {
	var resp aliyunTopUrlVisitResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return err
	}
	if resp.Code != "" {
		return fmt.Errorf("aliyun cdn error %s: %s", resp.Code, resp.Message)
	}
	for _, item := range resp.Url200List.UrlList {
		count := parseJSONInt64(item.VisitData)
		if count <= 0 {
			continue
		}
		appID, ok := ExtractAppDownloadFromPath(item.UrlDetail)
		if !ok {
			continue
		}
		buckets[AppDownloadDailyKey{AppID: appID, DayUTC: dayUTC, Source: AppSourceCNCDN}] += count
	}
	return nil
}

// FetchDownloads queries Aliyun CDN DescribeDomainTopUrlVisit per domain and UTC day (clamped to 30 days).
func (c *AliyunCDNClient) FetchDownloads(ctx context.Context, domains []string, startDate, endDate string) (map[AppDownloadDailyKey]int64, error) {
	buckets := make(map[AppDownloadDailyKey]int64)
	if len(domains) == 0 {
		return buckets, nil
	}
	clampedStart, _, err := ClampCloudflareStart(startDate, endDate)
	if err != nil {
		return nil, err
	}
	startTime, err := time.Parse("2006-01-02", clampedStart)
	if err != nil {
		return nil, err
	}
	endTime, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil, err
	}
	baseURL := strings.TrimRight(c.BaseURL, "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(defaultAliyunCDNURL, "/")
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	nowFn := c.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}

	for _, domain := range domains {
		domain = strings.TrimSpace(domain)
		if domain == "" {
			continue
		}
		for day := startTime; !day.After(endTime); day = day.AddDate(0, 0, 1) {
			dayStr := day.Format("2006-01-02")
			params := map[string]string{
				"Action":           "DescribeDomainTopUrlVisit",
				"DomainName":       domain,
				"StartTime":        dayStr + "T00:00:00Z",
				"Format":           "JSON",
				"Version":          "2018-05-10",
				"AccessKeyId":      c.AccessKeyID,
				"SignatureMethod":  "HMAC-SHA1",
				"Timestamp":        nowFn().UTC().Format("2006-01-02T15:04:05Z"),
				"SignatureVersion": "1.0",
				"SignatureNonce":   randomNonce(),
			}
			params["Signature"] = signAliyunRPC(http.MethodGet, params, c.AccessKeySecret)

			q := url.Values{}
			for k, v := range params {
				q.Set(k, v)
			}
			reqURL := baseURL + "/?" + q.Encode()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
			if err != nil {
				return nil, err
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				return nil, fmt.Errorf("aliyun cdn request domain=%s day=%s: %w", domain, dayStr, err)
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
			resp.Body.Close()
			if err != nil {
				return nil, fmt.Errorf("aliyun cdn read domain=%s day=%s: %w", domain, dayStr, err)
			}
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("aliyun cdn HTTP %d domain=%s day=%s: %s", resp.StatusCode, domain, dayStr, truncateForErr(body))
			}
			if err := mergeAliyunTopUrlVisit(body, dayStr, buckets); err != nil {
				return nil, fmt.Errorf("aliyun cdn parse domain=%s day=%s: %w", domain, dayStr, err)
			}
		}
	}
	return buckets, nil
}

// GitHubReleasesClient sums lifetime installer asset download_count values from GitHub Releases.
type GitHubReleasesClient struct {
	Token      string
	BaseURL    string
	HTTPClient *http.Client
}

// NewGitHubReleasesClient constructs a GitHubReleasesClient (token is optional for public repos).
func NewGitHubReleasesClient(token string) *GitHubReleasesClient {
	return &GitHubReleasesClient{
		Token:      strings.TrimSpace(token),
		BaseURL:    defaultGitHubAPIBase,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// ParseAppGitHubRepos parses "xconnect=owner/repo,xworkmate=owner/repo".
func ParseAppGitHubRepos(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		appID := NormalizeAppID(kv[0])
		repo := strings.TrimSpace(kv[1])
		if appID != "" && strings.Contains(repo, "/") {
			out[appID] = repo
		}
	}
	return out
}

type ghRelease struct {
	Assets []struct {
		Name          string `json:"name"`
		DownloadCount int64  `json:"download_count"`
	} `json:"assets"`
}

// FetchDownloads fetches lifetime installer download counts for each app->repo mapping,
// stored under day_utc = CumulativeDaySentinel and source = AppSourceGHRelease.
func (c *GitHubReleasesClient) FetchDownloads(ctx context.Context, repos map[string]string) (map[AppDownloadDailyKey]int64, error) {
	buckets := make(map[AppDownloadDailyKey]int64)
	baseURL := strings.TrimRight(c.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultGitHubAPIBase
	}
	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	appIDs := make([]string, 0, len(repos))
	for k := range repos {
		appIDs = append(appIDs, k)
	}
	sort.Strings(appIDs)

	for _, rawAppID := range appIDs {
		appID := NormalizeAppID(rawAppID)
		repo := strings.TrimSpace(repos[rawAppID])
		if appID == "" || repo == "" {
			continue
		}
		var sum int64
		for page := 1; page <= 10; page++ {
			endpoint := fmt.Sprintf("%s/repos/%s/releases?per_page=100&page=%d", baseURL, repo, page)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", "application/vnd.github+json")
			req.Header.Set("User-Agent", "xworktech-content-stats-sync")
			if c.Token != "" {
				req.Header.Set("Authorization", "Bearer "+c.Token)
			}
			resp, err := httpClient.Do(req)
			if err != nil {
				return nil, fmt.Errorf("github releases repo=%s page=%d: %w", repo, page, err)
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
			resp.Body.Close()
			if err != nil {
				return nil, fmt.Errorf("github releases read repo=%s page=%d: %w", repo, page, err)
			}
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("github releases HTTP %d repo=%s page=%d: %s", resp.StatusCode, repo, page, truncateForErr(body))
			}
			var releases []ghRelease
			if err := json.Unmarshal(body, &releases); err != nil {
				return nil, fmt.Errorf("github releases decode repo=%s page=%d: %w", repo, page, err)
			}
			for _, rel := range releases {
				for _, asset := range rel.Assets {
					if asset.DownloadCount > 0 && IsInstallerAssetName(asset.Name) {
						sum += asset.DownloadCount
					}
				}
			}
			if len(releases) < 100 {
				break
			}
		}
		buckets[AppDownloadDailyKey{
			AppID:  appID,
			DayUTC: CumulativeDaySentinel,
			Source: AppSourceGHRelease,
		}] = sum
	}
	return buckets, nil
}

// ReservedStoreFetcher reserves a clean AppDownloadFetcher slot for future app store integrations.
type ReservedStoreFetcher struct {
	name         string
	requiredEnvs []string
}

func (f ReservedStoreFetcher) Name() string { return f.name }

func (f ReservedStoreFetcher) Configured() bool {
	for _, k := range f.requiredEnvs {
		if strings.TrimSpace(os.Getenv(k)) == "" {
			return false
		}
	}
	return len(f.requiredEnvs) > 0
}

func (f ReservedStoreFetcher) Fetch(_ context.Context, _, _ string) (map[AppDownloadDailyKey]int64, error) {
	return nil, nil
}

// NewReservedStoreFetchers returns placeholder fetchers for App Store Connect, Google Play, and Microsoft Store.
func NewReservedStoreFetchers() []AppDownloadFetcher {
	return []AppDownloadFetcher{
		ReservedStoreFetcher{
			name: AppSourceAppStore,
			requiredEnvs: []string{
				"APP_STORE_CONNECT_KEY_ID",
				"APP_STORE_CONNECT_ISSUER_ID",
				"APP_STORE_CONNECT_PRIVATE_KEY",
			},
		},
		ReservedStoreFetcher{
			name: AppSourceGooglePlay,
			requiredEnvs: []string{
				"GOOGLE_PLAY_REPORTS_BUCKET",
				"GOOGLE_PLAY_SERVICE_ACCOUNT_JSON",
			},
		},
		ReservedStoreFetcher{
			name: AppSourceMSStore,
			requiredEnvs: []string{
				"MS_PARTNER_TENANT_ID",
				"MS_PARTNER_CLIENT_ID",
				"MS_PARTNER_CLIENT_SECRET",
			},
		},
	}
}

// AggregateAppDownloadDailyRows converts bucket map into sorted AppDownloadDailyRow slice.
func AggregateAppDownloadDailyRows(buckets map[AppDownloadDailyKey]int64, updatedAt string) []AppDownloadDailyRow {
	rows := make([]AppDownloadDailyRow, 0, len(buckets))
	for k, v := range buckets {
		if v < 0 {
			continue
		}
		if v == 0 && k.DayUTC != CumulativeDaySentinel {
			continue
		}
		rows = append(rows, AppDownloadDailyRow{
			AppID:     NormalizeAppID(k.AppID),
			DayUTC:    k.DayUTC,
			Source:    k.Source,
			Downloads: v,
			UpdatedAt: updatedAt,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].AppID != rows[j].AppID {
			return rows[i].AppID < rows[j].AppID
		}
		if rows[i].DayUTC != rows[j].DayUTC {
			return rows[i].DayUTC < rows[j].DayUTC
		}
		return rows[i].Source < rows[j].Source
	})
	return rows
}

// ComputeAppDownloadTotals rolls up daily rows into cumulative totals per canonical app ID.
func ComputeAppDownloadTotals(rows []AppDownloadDailyRow, updatedAt string) []AppDownloadTotalRow {
	type acc struct {
		breakdown AppDownloadBreakdown
		sinceDate string
	}
	byApp := make(map[string]*acc)
	for _, r := range rows {
		if r.Downloads <= 0 {
			continue
		}
		appID := NormalizeAppID(r.AppID)
		if appID == "" {
			continue
		}
		a := byApp[appID]
		if a == nil {
			a = &acc{}
			byApp[appID] = a
		}
		if r.DayUTC != "" && r.DayUTC != CumulativeDaySentinel {
			if a.sinceDate == "" || r.DayUTC < a.sinceDate {
				a.sinceDate = r.DayUTC
			}
		}
		switch r.Source {
		case AppSourceCFDL:
			a.breakdown.CFDirect += r.Downloads
		case AppSourceCNCDN:
			a.breakdown.CNDirect += r.Downloads
		case AppSourceGHRelease:
			a.breakdown.GitHubReleases += r.Downloads
		case AppSourceAppStore:
			a.breakdown.AppStore += r.Downloads
		case AppSourceTestFlight:
			a.breakdown.TestFlight += r.Downloads
		case AppSourceGooglePlay:
			a.breakdown.GooglePlay += r.Downloads
		case AppSourceMSStore:
			a.breakdown.MSStore += r.Downloads
		}
	}

	appIDs := make([]string, 0, len(byApp))
	for id := range byApp {
		appIDs = append(appIDs, id)
	}
	sort.Strings(appIDs)

	out := make([]AppDownloadTotalRow, 0, len(appIDs))
	for _, id := range appIDs {
		a := byApp[id]
		direct := a.breakdown.CFDirect + a.breakdown.CNDirect + a.breakdown.GitHubReleases
		store := a.breakdown.AppStore + a.breakdown.TestFlight + a.breakdown.GooglePlay + a.breakdown.MSStore
		bdJSON, err := json.Marshal(a.breakdown)
		if err != nil {
			bdJSON = []byte("{}")
		}
		out = append(out, AppDownloadTotalRow{
			AppID:         id,
			Total:         direct + store,
			DirectTotal:   direct,
			StoreTotal:    store,
			BreakdownJSON: string(bdJSON),
			SinceDate:     a.sinceDate,
			UpdatedAt:     updatedAt,
		})
	}
	return out
}
