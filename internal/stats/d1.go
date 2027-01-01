package stats

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultCFAPIBaseURL = "https://api.cloudflare.com"
	// Stay safely under Cloudflare D1's 100 bound parameters per statement limit.
	d1DailyBatchSize  = 18 // 18 * 5 = 90 params
	d1TotalsBatchSize = 12 // 12 * 8 = 96 params
	d1PathQueryBatch  = 50 // 50 params
)

// D1Client executes parameterized SQL against Cloudflare D1 HTTP API.
type D1Client struct {
	AccountID  string
	DatabaseID string
	APIToken   string
	BaseURL    string
	HTTPClient *http.Client
}

// NewD1Client constructs a D1Client for the given account, database ID, and API token.
func NewD1Client(accountID, databaseID, apiToken string) (*D1Client, error) {
	accountID = strings.TrimSpace(accountID)
	databaseID = strings.TrimSpace(databaseID)
	apiToken = strings.TrimSpace(apiToken)
	if accountID == "" || databaseID == "" || apiToken == "" {
		return nil, fmt.Errorf("%w: CLOUDFLARE_ACCOUNT_ID, CLOUDFLARE_D1_DATABASE_ID, and CLOUDFLARE_API_TOKEN are required", ErrMissingCredentials)
	}
	return &D1Client{
		AccountID:  accountID,
		DatabaseID: databaseID,
		APIToken:   apiToken,
		BaseURL:    defaultCFAPIBaseURL,
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

type d1QueryRequest struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params,omitempty"`
}

type d1QueryResponse struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result []struct {
		Success bool              `json:"success"`
		Results []json.RawMessage `json:"results"`
	} `json:"result"`
}

// Query executes a single parameterized SQL query on D1 and returns raw JSON rows from the first result set.
func (c *D1Client) Query(ctx context.Context, sqlText string, params []any) ([]json.RawMessage, error) {
	baseURL := strings.TrimRight(c.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultCFAPIBaseURL
	}
	endpoint := fmt.Sprintf("%s/client/v4/accounts/%s/d1/database/%s/query", baseURL, c.AccountID, c.DatabaseID)
	payload, err := json.Marshal(d1QueryRequest{SQL: sqlText, Params: params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIToken)
	req.Header.Set("Content-Type", "application/json")

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("D1 query request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("read D1 query response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("D1 query HTTP %d: %s", resp.StatusCode, truncateForErr(body))
	}
	var out d1QueryResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode D1 query response: %w", err)
	}
	if !out.Success || len(out.Errors) > 0 {
		msgs := make([]string, 0, len(out.Errors))
		for _, e := range out.Errors {
			msgs = append(msgs, fmt.Sprintf("%d:%s", e.Code, e.Message))
		}
		return nil, fmt.Errorf("D1 query error: %s", strings.Join(msgs, "; "))
	}
	if len(out.Result) == 0 {
		return nil, nil
	}
	return out.Result[0].Results, nil
}

// UpsertDaily idempotently upserts daily rows in batched parameterized statements.
func (c *D1Client) UpsertDaily(ctx context.Context, rows []DailyRow) error {
	for start := 0; start < len(rows); start += d1DailyBatchSize {
		end := min(start+d1DailyBatchSize, len(rows))
		chunk := rows[start:end]
		placeholders := make([]string, len(chunk))
		params := make([]any, 0, len(chunk)*5)
		for i, r := range chunk {
			placeholders[i] = "(?, ?, ?, ?, ?)"
			params = append(params, r.Path, r.DayUTC, r.Source, r.Views, r.UpdatedAt)
		}
		sqlText := "INSERT INTO page_stats_daily (path, day_utc, source, views, updated_at) VALUES " +
			strings.Join(placeholders, ", ") +
			" ON CONFLICT(path, day_utc, source) DO UPDATE SET views = excluded.views, updated_at = excluded.updated_at"
		if _, err := c.Query(ctx, sqlText, params); err != nil {
			return fmt.Errorf("upsert page_stats_daily batch [%d:%d]: %w", start, end, err)
		}
	}
	return nil
}

// ReadDailyForPaths fetches all historical daily rows for the specified paths.
func (c *D1Client) ReadDailyForPaths(ctx context.Context, paths []string) ([]DailyRow, error) {
	var all []DailyRow
	for start := 0; start < len(paths); start += d1PathQueryBatch {
		end := min(start+d1PathQueryBatch, len(paths))
		chunk := paths[start:end]
		placeholders := make([]string, len(chunk))
		params := make([]any, len(chunk))
		for i, p := range chunk {
			placeholders[i] = "?"
			params[i] = p
		}
		sqlText := "SELECT path, day_utc, source, views, updated_at FROM page_stats_daily WHERE path IN (" +
			strings.Join(placeholders, ", ") + ") ORDER BY path, day_utc, source"
		rawRows, err := c.Query(ctx, sqlText, params)
		if err != nil {
			return nil, fmt.Errorf("read page_stats_daily batch [%d:%d]: %w", start, end, err)
		}
		rows, err := decodeDailyRows(rawRows)
		if err != nil {
			return nil, err
		}
		all = append(all, rows...)
	}
	return all, nil
}

// ReadAllDaily fetches all rows from page_stats_daily for full totals recomputation.
func (c *D1Client) ReadAllDaily(ctx context.Context) ([]DailyRow, error) {
	rawRows, err := c.Query(ctx, "SELECT path, day_utc, source, views, updated_at FROM page_stats_daily ORDER BY path, day_utc, source", nil)
	if err != nil {
		return nil, fmt.Errorf("read all page_stats_daily: %w", err)
	}
	return decodeDailyRows(rawRows)
}

func decodeDailyRows(raw []json.RawMessage) ([]DailyRow, error) {
	out := make([]DailyRow, 0, len(raw))
	for _, item := range raw {
		var r DailyRow
		if err := json.Unmarshal(item, &r); err != nil {
			return nil, fmt.Errorf("decode DailyRow: %w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

// UpsertTotals idempotently upserts cumulative totals rows in batched parameterized statements.
func (c *D1Client) UpsertTotals(ctx context.Context, totals []TotalRow) error {
	for start := 0; start < len(totals); start += d1TotalsBatchSize {
		end := min(start+d1TotalsBatchSize, len(totals))
		chunk := totals[start:end]
		placeholders := make([]string, len(chunk))
		params := make([]any, 0, len(chunk)*8)
		for i, t := range chunk {
			placeholders[i] = "(?, ?, ?, ?, ?, ?, ?, ?)"
			params = append(params, t.Path, t.HumanTotal, t.BotTotal, t.AIBotTotal, t.CrawlerTotal, t.BreakdownJSON, t.SinceDate, t.UpdatedAt)
		}
		sqlText := "INSERT INTO page_stats_totals (path, human_total, bot_total, ai_bot_total, crawler_total, breakdown_json, since_date, updated_at) VALUES " +
			strings.Join(placeholders, ", ") +
			" ON CONFLICT(path) DO UPDATE SET human_total = excluded.human_total, bot_total = excluded.bot_total, " +
			"ai_bot_total = excluded.ai_bot_total, crawler_total = excluded.crawler_total, " +
			"breakdown_json = excluded.breakdown_json, since_date = excluded.since_date, updated_at = excluded.updated_at"
		if _, err := c.Query(ctx, sqlText, params); err != nil {
			return fmt.Errorf("upsert page_stats_totals batch [%d:%d]: %w", start, end, err)
		}
	}
	return nil
}

// UpsertAppDownloadDaily idempotently upserts app download daily rows into D1.
func (c *D1Client) UpsertAppDownloadDaily(ctx context.Context, rows []AppDownloadDailyRow) error {
	for start := 0; start < len(rows); start += d1DailyBatchSize {
		end := min(start+d1DailyBatchSize, len(rows))
		chunk := rows[start:end]
		placeholders := make([]string, len(chunk))
		params := make([]any, 0, len(chunk)*5)
		for i, r := range chunk {
			placeholders[i] = "(?, ?, ?, ?, ?)"
			params = append(params, r.AppID, r.DayUTC, r.Source, r.Downloads, r.UpdatedAt)
		}
		sqlText := "INSERT INTO app_downloads_daily (app_id, day_utc, source, downloads, updated_at) VALUES " +
			strings.Join(placeholders, ", ") +
			" ON CONFLICT(app_id, day_utc, source) DO UPDATE SET downloads = excluded.downloads, updated_at = excluded.updated_at"
		if _, err := c.Query(ctx, sqlText, params); err != nil {
			return fmt.Errorf("upsert app_downloads_daily batch [%d:%d]: %w", start, end, err)
		}
	}
	return nil
}

// LoadAppDownloadDaily reads all rows from app_downloads_daily for rollup recomputation.
func (c *D1Client) LoadAppDownloadDaily(ctx context.Context) ([]AppDownloadDailyRow, error) {
	rawRows, err := c.Query(ctx, "SELECT app_id, day_utc, source, downloads, updated_at FROM app_downloads_daily ORDER BY app_id, day_utc, source", nil)
	if err != nil {
		return nil, fmt.Errorf("read app_downloads_daily: %w", err)
	}
	out := make([]AppDownloadDailyRow, 0, len(rawRows))
	for _, item := range rawRows {
		var r AppDownloadDailyRow
		if err := json.Unmarshal(item, &r); err != nil {
			return nil, fmt.Errorf("decode AppDownloadDailyRow: %w", err)
		}
		out = append(out, r)
	}
	return out, nil
}

// UpsertAppDownloadTotals idempotently upserts cumulative app download totals into D1.
func (c *D1Client) UpsertAppDownloadTotals(ctx context.Context, totals []AppDownloadTotalRow) error {
	for start := 0; start < len(totals); start += d1TotalsBatchSize {
		end := min(start+d1TotalsBatchSize, len(totals))
		chunk := totals[start:end]
		placeholders := make([]string, len(chunk))
		params := make([]any, 0, len(chunk)*7)
		for i, t := range chunk {
			placeholders[i] = "(?, ?, ?, ?, ?, ?, ?)"
			params = append(params, t.AppID, t.Total, t.DirectTotal, t.StoreTotal, t.BreakdownJSON, t.SinceDate, t.UpdatedAt)
		}
		sqlText := "INSERT INTO app_downloads_totals (app_id, total, direct_total, store_total, breakdown_json, since_date, updated_at) VALUES " +
			strings.Join(placeholders, ", ") +
			" ON CONFLICT(app_id) DO UPDATE SET total = excluded.total, direct_total = excluded.direct_total, " +
			"store_total = excluded.store_total, breakdown_json = excluded.breakdown_json, " +
			"since_date = excluded.since_date, updated_at = excluded.updated_at"
		if _, err := c.Query(ctx, sqlText, params); err != nil {
			return fmt.Errorf("upsert app_downloads_totals batch [%d:%d]: %w", start, end, err)
		}
	}
	return nil
}
