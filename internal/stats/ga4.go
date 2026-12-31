package stats

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	defaultGA4TokenURL   = "https://oauth2.googleapis.com/token"
	defaultGA4DataAPIURL = "https://analyticsdata.googleapis.com/v1beta"
	ga4Scope             = "https://www.googleapis.com/auth/analytics.readonly"
	ga4PageSize          = 10000
)

// ServiceAccount holds the minimal fields required from a GCP service account JSON key.
type ServiceAccount struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// GA4Client queries the GA4 Data API v1beta using stdlib RS256 Service Account JWT auth.
type GA4Client struct {
	PropertyID string
	SA         ServiceAccount
	HTTPClient *http.Client
	BaseURL    string
	TokenURL   string
	PageSize   int
	NowFunc    func() time.Time
}

// NewGA4Client parses a raw service account JSON payload and builds a GA4Client.
func NewGA4Client(propertyID string, saJSON []byte) (*GA4Client, error) {
	propertyID = strings.TrimSpace(propertyID)
	if propertyID == "" {
		return nil, fmt.Errorf("%w: GA4_PROPERTY_ID is required", ErrMissingCredentials)
	}
	if len(bytes.TrimSpace(saJSON)) == 0 {
		return nil, fmt.Errorf("%w: GA4_SERVICE_ACCOUNT_JSON is required", ErrMissingCredentials)
	}
	var sa ServiceAccount
	if err := json.Unmarshal(saJSON, &sa); err != nil {
		return nil, fmt.Errorf("parse GA4 service account JSON: %w", err)
	}
	if strings.TrimSpace(sa.ClientEmail) == "" || strings.TrimSpace(sa.PrivateKey) == "" {
		return nil, errors.New("GA4 service account JSON missing client_email or private_key")
	}
	tokenURL := strings.TrimSpace(sa.TokenURI)
	if tokenURL == "" {
		tokenURL = defaultGA4TokenURL
	}
	return &GA4Client{
		PropertyID: propertyID,
		SA:         sa,
		HTTPClient: &http.Client{Timeout: 60 * time.Second},
		BaseURL:    defaultGA4DataAPIURL,
		TokenURL:   tokenURL,
		NowFunc:    time.Now,
	}, nil
}

// FetchPageViews queries GA4 screenPageViews by (date, pagePath) for [startDate, endDate] inclusive.
// Dates must be in YYYY-MM-DD format. Paths are normalized via norm and aggregated into buckets.
func (c *GA4Client) FetchPageViews(ctx context.Context, startDate, endDate string, norm *Normalizer) (map[DailyKey]int64, error) {
	token, err := c.fetchAccessToken(ctx)
	if err != nil {
		return nil, err
	}

	baseURL := strings.TrimRight(c.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultGA4DataAPIURL
	}
	endpoint := fmt.Sprintf("%s/properties/%s:runReport", baseURL, url.PathEscape(c.PropertyID))

	pageSize := c.PageSize
	if pageSize <= 0 {
		pageSize = ga4PageSize
	}

	buckets := make(map[DailyKey]int64)
	offset := 0
	for {
		reqBody := ga4RunReportRequest{
			DateRanges: []ga4DateRange{{StartDate: startDate, EndDate: endDate}},
			Dimensions: []ga4NamedField{{Name: "date"}, {Name: "pagePath"}},
			Metrics:    []ga4NamedField{{Name: "screenPageViews"}},
			Limit:      pageSize,
			Offset:     offset,
		}
		resp, err := c.runReport(ctx, endpoint, token, reqBody)
		if err != nil {
			return nil, err
		}
		mergeGA4Rows(resp.Rows, norm, buckets)
		if len(resp.Rows) == 0 {
			break
		}
		offset += len(resp.Rows)
		if resp.RowCount > 0 && offset >= resp.RowCount {
			break
		}
		if len(resp.Rows) < pageSize {
			break
		}
	}
	return buckets, nil
}

func (c *GA4Client) fetchAccessToken(ctx context.Context) (string, error) {
	tokenURL := strings.TrimSpace(c.TokenURL)
	if tokenURL == "" {
		tokenURL = defaultGA4TokenURL
	}
	now := time.Now
	if c.NowFunc != nil {
		now = c.NowFunc
	}
	assertion, err := signServiceAccountJWT(c.SA, tokenURL, ga4Scope, now())
	if err != nil {
		return "", err
	}

	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("request Google OAuth token: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read Google OAuth token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google OAuth token exchange failed: HTTP %d", resp.StatusCode)
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", fmt.Errorf("decode Google OAuth token response: %w", err)
	}
	if tokenResp.AccessToken == "" {
		return "", errors.New("Google OAuth token response missing access_token")
	}
	return tokenResp.AccessToken, nil
}

func signServiceAccountJWT(sa ServiceAccount, audience, scope string, now time.Time) (string, error) {
	privKey, err := parseRSAPrivateKey(sa.PrivateKey)
	if err != nil {
		return "", err
	}

	headerJSON, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
	})
	if err != nil {
		return "", err
	}
	iat := now.UTC().Unix()
	claimsJSON, err := json.Marshal(map[string]any{
		"iss":   sa.ClientEmail,
		"scope": scope,
		"aud":   audience,
		"iat":   iat,
		"exp":   iat + 3600,
	})
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign service account JWT: %w", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func parseRSAPrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemStr)))
	if block == nil {
		return nil, errors.New("invalid PEM block in GA4 private_key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("GA4 private_key is not an RSA key")
		}
		return rsaKey, nil
	}
	rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse RSA private key: %w", err)
	}
	return rsaKey, nil
}

type ga4RunReportRequest struct {
	DateRanges []ga4DateRange  `json:"dateRanges"`
	Dimensions []ga4NamedField `json:"dimensions"`
	Metrics    []ga4NamedField `json:"metrics"`
	Limit      int             `json:"limit"`
	Offset     int             `json:"offset"`
}

type ga4DateRange struct {
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type ga4NamedField struct {
	Name string `json:"name"`
}

type ga4RunReportResponse struct {
	Rows     []ga4Row `json:"rows"`
	RowCount int      `json:"rowCount"`
}

type ga4Row struct {
	DimensionValues []ga4Value `json:"dimensionValues"`
	MetricValues    []ga4Value `json:"metricValues"`
}

type ga4Value struct {
	Value string `json:"value"`
}

func (c *GA4Client) runReport(ctx context.Context, endpoint, token string, reqBody ga4RunReportRequest) (*ga4RunReportResponse, error) {
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	httpClient := c.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call GA4 runReport: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("read GA4 runReport response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GA4 runReport failed: HTTP %d: %s", resp.StatusCode, truncateForErr(body))
	}
	var out ga4RunReportResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode GA4 runReport response: %w", err)
	}
	return &out, nil
}

// ParseGA4ReportResponse parses a GA4 runReport JSON payload and merges normalized rows into buckets.
func ParseGA4ReportResponse(data []byte, norm *Normalizer) (map[DailyKey]int64, int, error) {
	var resp ga4RunReportResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, 0, fmt.Errorf("parse GA4 report JSON: %w", err)
	}
	buckets := make(map[DailyKey]int64)
	mergeGA4Rows(resp.Rows, norm, buckets)
	return buckets, resp.RowCount, nil
}

func mergeGA4Rows(rows []ga4Row, norm *Normalizer, buckets map[DailyKey]int64) {
	for _, row := range rows {
		if len(row.DimensionValues) < 2 || len(row.MetricValues) < 1 {
			continue
		}
		day := formatGA4Date(row.DimensionValues[0].Value)
		if day == "" {
			continue
		}
		canonical, ok := norm.Normalize(row.DimensionValues[1].Value)
		if !ok {
			continue
		}
		views, err := strconv.ParseInt(strings.TrimSpace(row.MetricValues[0].Value), 10, 64)
		if err != nil || views <= 0 {
			continue
		}
		buckets[DailyKey{Path: canonical, DayUTC: day, Source: SourceGA4}] += views
	}
}

func formatGA4Date(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) == 8 && !strings.Contains(s, "-") {
		return s[0:4] + "-" + s[4:6] + "-" + s[6:8]
	}
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		return s
	}
	return ""
}

func truncateForErr(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 256 {
		return s[:256] + "..."
	}
	return s
}
