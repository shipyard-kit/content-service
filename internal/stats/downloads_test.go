package stats

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExtractAppDownloadFromPath(t *testing.T) {
	cases := []struct {
		input string
		appID string
		ok    bool
	}{
		{"/releases/xconnect/v1.2.2/xconnect.dmg", "xconnect", true},
		{"https://cn-dl.xworktech.com/releases/xconnect/v1.2.2/xconnect-windows-v1.2.2.msi?ref=portal", "xconnect", true},
		{"/releases/xconnect-app/v1.2.2-55/app-release.apk", "xconnect", true},
		{"/releases/xworkmate/v1.2.10/XWorkmate.dmg", "xworkmate", true},
		{"/releases/xconnect-one/v0.1.27/xconnect-one-linux-amd64.tar.gz", "xconnect-one", true},
		{"/releases/xconnect/release-matrix.json", "", false},
		{"/releases/xconnect/v1.2.2/matrix.json", "", false},
		{"/releases/xconnect/v1.2.2/SHA256SUMS.txt", "", false},
		{"/releases/xconnect/v1.2.2/xconnect.dmg.sha256", "", false},
		{"/releases/_health/probe.json", "", false},
		{"/robots.txt", "", false},
		{"/", "", false},
	}
	for _, tc := range cases {
		gotApp, gotOK := ExtractAppDownloadFromPath(tc.input)
		if gotOK != tc.ok || gotApp != tc.appID {
			t.Errorf("ExtractAppDownloadFromPath(%q) = (%q, %v), want (%q, %v)", tc.input, gotApp, gotOK, tc.appID, tc.ok)
		}
	}
}

func TestParseCFDownloadsResponse(t *testing.T) {
	raw := []byte(`{
		"data": {
			"viewer": {
				"zones": [{
					"httpRequestsAdaptiveGroups": [
						{"count": 12, "dimensions": {"date": "2026-12-30", "clientRequestPath": "/releases/xconnect/v1.2.2/xconnect.dmg"}},
						{"count": 8, "dimensions": {"date": "2026-12-30", "clientRequestPath": "/releases/xconnect/v1.2.2/app-release.apk"}},
						{"count": 999, "dimensions": {"date": "2026-12-30", "clientRequestPath": "/releases/xconnect/release-matrix.json"}},
						{"count": 5, "dimensions": {"date": "2026-12-30", "clientRequestPath": "/releases/xworkmate/v1.2.10/XWorkmate.dmg"}}
					]
				}]
			}
		}
	}`)
	got, err := ParseCFDownloadsResponse(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got[AppDownloadDailyKey{AppID: "xconnect", DayUTC: "2026-12-30", Source: AppSourceCFDL}] != 20 {
		t.Fatalf("expected xconnect=20, got %+v", got)
	}
	if got[AppDownloadDailyKey{AppID: "xworkmate", DayUTC: "2026-12-30", Source: AppSourceCFDL}] != 5 {
		t.Fatalf("expected xworkmate=5, got %+v", got)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 buckets, got %d", len(got))
	}
}

func TestParseAliyunTopUrlVisit(t *testing.T) {
	raw := []byte(`{
		"Url200List": {
			"UrlList": [
				{"UrlDetail": "https://cn-dl.svc.plus/releases/xconnect/v1.2.2/xconnect-windows-v1.2.2.msi", "VisitData": 8},
				{"UrlDetail": "https://cn-dl.svc.plus/releases/xconnect/release-matrix.json", "VisitData": 19},
				{"UrlDetail": "https://cn-dl.xworktech.com/releases/xworkmate/v1.2.10/XWorkmate.zip", "VisitData": "3"}
			]
		}
	}`)
	got, err := ParseAliyunTopUrlVisit(raw, "2026-12-31")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got[AppDownloadDailyKey{AppID: "xconnect", DayUTC: "2026-12-31", Source: AppSourceCNCDN}] != 8 {
		t.Fatalf("expected xconnect=8, got %+v", got)
	}
	if got[AppDownloadDailyKey{AppID: "xworkmate", DayUTC: "2026-12-31", Source: AppSourceCNCDN}] != 3 {
		t.Fatalf("expected xworkmate=3, got %+v", got)
	}
}

func TestGitHubReleasesFetchAndRollup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/shipyard-products/xconnect-app/releases" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"assets": []map[string]any{
					{"name": "xconnect.dmg", "download_count": 15},
					{"name": "SHA256SUMS.txt", "download_count": 100},
					{"name": "matrix.json", "download_count": 50},
					{"name": "app-release.apk", "download_count": 9},
				},
			},
		})
	}))
	defer srv.Close()

	client := NewGitHubReleasesClient("")
	client.BaseURL = srv.URL
	got, err := client.FetchDownloads(context.Background(), map[string]string{"xconnect": "shipyard-products/xconnect-app"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	key := AppDownloadDailyKey{AppID: "xconnect", DayUTC: CumulativeDaySentinel, Source: AppSourceGHRelease}
	if got[key] != 24 {
		t.Fatalf("expected gh_release=24, got %d", got[key])
	}

	daily := []AppDownloadDailyRow{
		{AppID: "xconnect", DayUTC: "2026-12-29", Source: AppSourceCFDL, Downloads: 10},
		{AppID: "xconnect", DayUTC: "2026-12-30", Source: AppSourceCNCDN, Downloads: 6},
		{AppID: "xconnect", DayUTC: CumulativeDaySentinel, Source: AppSourceGHRelease, Downloads: 24},
		{AppID: "xconnect", DayUTC: "2026-12-31", Source: AppSourceAppStore, Downloads: 50},
	}
	totals := ComputeAppDownloadTotals(daily, "2027-01-01T00:00:00Z")
	if len(totals) != 1 {
		t.Fatalf("expected 1 total row, got %d", len(totals))
	}
	row := totals[0]
	if row.DirectTotal != 40 || row.StoreTotal != 50 || row.Total != 90 || row.SinceDate != "2026-12-29" {
		t.Fatalf("unexpected total row: %+v", row)
	}
}
