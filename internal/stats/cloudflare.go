package stats

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultCFGraphQLURL = "https://api.cloudflare.com/client/v4/graphql"
	cfGraphQLLimit      = 10000
	// Stay strictly within Cloudflare GraphQL's 31-day rolling retention window ([end-29d, end] = 30 days inclusive).
	cfMaxRetentionDays = 30
)

// CloudflareClient queries Cloudflare GraphQL Analytics APIs.
type CloudflareClient struct {
	AccountID  string
	APIToken   string
	GraphQLURL string
	HTTPClient *http.Client
}

// NewCloudflareClient creates a CloudflareClient using the given account ID and API token.
func NewCloudflareClient(accountID, apiToken string) (*CloudflareClient, error) {
	accountID = strings.TrimSpace(accountID)
	apiToken = strings.TrimSpace(apiToken)
	if accountID == "" || apiToken == "" {
		return nil, fmt.Errorf("%w: CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN are required", ErrMissingCredentials)
	}
	return &CloudflareClient{
		AccountID:  accountID,
		APIToken:   apiToken,
		GraphQLURL: defaultCFGraphQLURL,
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
	}, nil
}

const cfRUMQuery = `query($accountId: String!, $siteTag: String!, $start: DateTime!, $end: DateTime!, $limit: Int!) {
  viewer {
    accounts(filter: {accountTag: $accountId}) {
      rumPageloadEventsAdaptiveGroups(
        filter: {AND: [{siteTag: $siteTag}, {datetime_geq: $start}, {datetime_lt: $end}]}
        limit: $limit
        orderBy: [date_ASC]
      ) {
        count
        dimensions {
          date
          requestPath
        }
      }
    }
  }
}`

const cfZoneBotsQuery = `query($zoneId: String!, $start: DateTime!, $end: DateTime!, $limit: Int!) {
  viewer {
    zones(filter: {zoneTag: $zoneId}) {
      httpRequestsAdaptiveGroups(
        filter: {datetime_geq: $start, datetime_lt: $end, edgeResponseStatus: 200}
        limit: $limit
        orderBy: [date_ASC]
      ) {
        count
        dimensions {
          date
          clientRequestPath
          verifiedBotCategory
          userAgent
        }
      }
    }
  }
}`

const cfZoneBotsNoUAQuery = `query($zoneId: String!, $start: DateTime!, $end: DateTime!, $limit: Int!) {
  viewer {
    zones(filter: {zoneTag: $zoneId}) {
      httpRequestsAdaptiveGroups(
        filter: {datetime_geq: $start, datetime_lt: $end, edgeResponseStatus: 200}
        limit: $limit
        orderBy: [date_ASC]
      ) {
        count
        dimensions {
          date
          clientRequestPath
          verifiedBotCategory
        }
      }
    }
  }
}`

type cfGraphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

type cfGraphQLError struct {
	Message string `json:"message"`
}

type cfRUMResponse struct {
	Data struct {
		Viewer struct {
			Accounts []struct {
				RUM []struct {
					Count      int64 `json:"count"`
					Dimensions struct {
						Date        string `json:"date"`
						RequestPath string `json:"requestPath"`
					} `json:"dimensions"`
				} `json:"rumPageloadEventsAdaptiveGroups"`
			} `json:"accounts"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []cfGraphQLError `json:"errors"`
}

type cfZoneBotsResponse struct {
	Data struct {
		Viewer struct {
			Zones []struct {
				Requests []struct {
					Count      int64 `json:"count"`
					Dimensions struct {
						Date                string `json:"date"`
						ClientRequestPath   string `json:"clientRequestPath"`
						VerifiedBotCategory string `json:"verifiedBotCategory"`
						UserAgent           string `json:"userAgent"`
					} `json:"dimensions"`
				} `json:"httpRequestsAdaptiveGroups"`
			} `json:"zones"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []cfGraphQLError `json:"errors"`
}

// FetchRUM queries Cloudflare Web Analytics (rumPageloadEventsAdaptiveGroups) for the given site tags
// across [startDate, endDate] inclusive, chunked per day.
func (c *CloudflareClient) FetchRUM(ctx context.Context, siteTags []string, startDate, endDate string, norm *Normalizer) (map[DailyKey]int64, error) {
	days, err := enumerateDays(startDate, endDate)
	if err != nil {
		return nil, err
	}
	buckets := make(map[DailyKey]int64)
	for _, rawTag := range siteTags {
		siteTag := strings.TrimSpace(rawTag)
		if siteTag == "" {
			continue
		}
		for _, day := range days {
			nextDay := day.AddDate(0, 0, 1)
			vars := map[string]any{
				"accountId": c.AccountID,
				"siteTag":   siteTag,
				"start":     day.Format("2006-01-02") + "T00:00:00Z",
				"end":       nextDay.Format("2006-01-02") + "T00:00:00Z",
				"limit":     cfGraphQLLimit,
			}
			body, err := c.doGraphQL(ctx, cfRUMQuery, vars)
			if err != nil {
				return nil, fmt.Errorf("fetch CF RUM siteTag=%s day=%s: %w", siteTag, day.Format("2006-01-02"), err)
			}
			if err := mergeCFRUMResponse(body, norm, buckets); err != nil {
				return nil, fmt.Errorf("parse CF RUM siteTag=%s day=%s: %w", siteTag, day.Format("2006-01-02"), err)
			}
		}
	}
	return buckets, nil
}

// FetchZoneBots queries Cloudflare httpRequestsAdaptiveGroups for edgeResponseStatus=200
// across the given zone IDs and [startDate, endDate] inclusive, chunked per day.
// If the zone plan rejects the userAgent field, it transparently retries without userAgent.
func (c *CloudflareClient) FetchZoneBots(ctx context.Context, zoneIDs []string, startDate, endDate string, norm *Normalizer) (map[DailyKey]int64, error) {
	days, err := enumerateDays(startDate, endDate)
	if err != nil {
		return nil, err
	}
	buckets := make(map[DailyKey]int64)
	for _, rawZone := range zoneIDs {
		zoneID := strings.TrimSpace(rawZone)
		if zoneID == "" {
			continue
		}
		useNoUA := false
		for _, day := range days {
			nextDay := day.AddDate(0, 0, 1)
			vars := map[string]any{
				"zoneId": zoneID,
				"start":  day.Format("2006-01-02") + "T00:00:00Z",
				"end":    nextDay.Format("2006-01-02") + "T00:00:00Z",
				"limit":  cfGraphQLLimit,
			}
			query := cfZoneBotsQuery
			if useNoUA {
				query = cfZoneBotsNoUAQuery
			}
			body, err := c.doGraphQL(ctx, query, vars)
			if err != nil {
				return nil, fmt.Errorf("fetch CF zone bots zone=%s day=%s: %w", zoneID, day.Format("2006-01-02"), err)
			}
			err = mergeCFZoneBotsResponse(body, norm, buckets)
			if err != nil && !useNoUA && strings.Contains(strings.ToLower(err.Error()), "useragent") {
				useNoUA = true
				body, err = c.doGraphQL(ctx, cfZoneBotsNoUAQuery, vars)
				if err != nil {
					return nil, fmt.Errorf("fetch CF zone bots (no UA) zone=%s day=%s: %w", zoneID, day.Format("2006-01-02"), err)
				}
				err = mergeCFZoneBotsResponse(body, norm, buckets)
			}
			if err != nil {
				return nil, fmt.Errorf("parse CF zone bots zone=%s day=%s: %w", zoneID, day.Format("2006-01-02"), err)
			}
		}
	}
	return buckets, nil
}

func (c *CloudflareClient) doGraphQL(ctx context.Context, query string, vars map[string]any) ([]byte, error) {
	endpoint := strings.TrimSpace(c.GraphQLURL)
	if endpoint == "" {
		endpoint = defaultCFGraphQLURL
	}
	payload, err := json.Marshal(cfGraphQLRequest{
		Query:     query,
		Variables: vars,
	})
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
		return nil, fmt.Errorf("Cloudflare GraphQL request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("read Cloudflare GraphQL response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Cloudflare GraphQL HTTP %d: %s", resp.StatusCode, truncateForErr(body))
	}
	return body, nil
}

// ParseCFRUMResponse parses a Cloudflare RUM GraphQL response into daily buckets.
func ParseCFRUMResponse(data []byte, norm *Normalizer) (map[DailyKey]int64, error) {
	buckets := make(map[DailyKey]int64)
	if err := mergeCFRUMResponse(data, norm, buckets); err != nil {
		return nil, err
	}
	return buckets, nil
}

func mergeCFRUMResponse(data []byte, norm *Normalizer, buckets map[DailyKey]int64) error {
	var resp cfRUMResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return errors.New(formatGraphQLErrors(resp.Errors))
	}
	for _, acct := range resp.Data.Viewer.Accounts {
		for _, item := range acct.RUM {
			if item.Count <= 0 {
				continue
			}
			day := strings.TrimSpace(item.Dimensions.Date)
			if day == "" {
				continue
			}
			canonical, ok := norm.Normalize(item.Dimensions.RequestPath)
			if !ok {
				continue
			}
			buckets[DailyKey{Path: canonical, DayUTC: day, Source: SourceCFRUM}] += item.Count
		}
	}
	return nil
}

// ParseCFZoneBotsResponse parses a Cloudflare httpRequestsAdaptiveGroups GraphQL response into daily buckets.
func ParseCFZoneBotsResponse(data []byte, norm *Normalizer) (map[DailyKey]int64, error) {
	buckets := make(map[DailyKey]int64)
	if err := mergeCFZoneBotsResponse(data, norm, buckets); err != nil {
		return nil, err
	}
	return buckets, nil
}

func mergeCFZoneBotsResponse(data []byte, norm *Normalizer, buckets map[DailyKey]int64) error {
	var resp cfZoneBotsResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return errors.New(formatGraphQLErrors(resp.Errors))
	}
	for _, zone := range resp.Data.Viewer.Zones {
		for _, item := range zone.Requests {
			if item.Count <= 0 {
				continue
			}
			source := ClassifyBotCategory(item.Dimensions.VerifiedBotCategory, item.Dimensions.UserAgent)
			if source == "" {
				continue
			}
			day := strings.TrimSpace(item.Dimensions.Date)
			if day == "" {
				continue
			}
			canonical, ok := norm.Normalize(item.Dimensions.ClientRequestPath)
			if !ok {
				continue
			}
			buckets[DailyKey{Path: canonical, DayUTC: day, Source: source}] += item.Count
		}
	}
	return nil
}

func formatGraphQLErrors(errs []cfGraphQLError) string {
	msgs := make([]string, 0, len(errs))
	for _, e := range errs {
		if strings.TrimSpace(e.Message) != "" {
			msgs = append(msgs, strings.TrimSpace(e.Message))
		}
	}
	if len(msgs) == 0 {
		return "unknown GraphQL error"
	}
	return strings.Join(msgs, "; ")
}

// ClampCloudflareStart clamps startDate to [max(startDate, endDate-29d), endDate]
// so Cloudflare GraphQL requests stay within Cloudflare's 31-day retention window.
func ClampCloudflareStart(startDate, endDate string) (string, bool, error) {
	start, err := time.Parse("2006-01-02", strings.TrimSpace(startDate))
	if err != nil {
		return "", false, fmt.Errorf("invalid start date %q: %w", startDate, err)
	}
	end, err := time.Parse("2006-01-02", strings.TrimSpace(endDate))
	if err != nil {
		return "", false, fmt.Errorf("invalid end date %q: %w", endDate, err)
	}
	if end.Before(start) {
		return "", false, fmt.Errorf("end date %s precedes start date %s", endDate, startDate)
	}
	floor := end.AddDate(0, 0, -(cfMaxRetentionDays - 1))
	if start.Before(floor) {
		return floor.Format("2006-01-02"), true, nil
	}
	return start.Format("2006-01-02"), false, nil
}

func enumerateDays(startDate, endDate string) ([]time.Time, error) {
	clampedStart, _, err := ClampCloudflareStart(startDate, endDate)
	if err != nil {
		return nil, err
	}
	start, _ := time.Parse("2006-01-02", clampedStart)
	end, _ := time.Parse("2006-01-02", strings.TrimSpace(endDate))
	var out []time.Time
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		out = append(out, d)
	}
	return out, nil
}
