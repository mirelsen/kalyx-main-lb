package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

const (
	zonePageSize = 50
)

// maxZonePages stops a runaway page loop. It is not a Cloudflare quota.
var maxZonePages = 40

var errZoneListTruncated = errors.New("cloudflare zone list stopped before the last page")

type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second, CheckRedirect: refuseRedirect}
	}
	return &Client{BaseURL: DefaultBaseURL, HTTP: httpClient}
}

func refuseRedirect(req *http.Request, via []*http.Request) error {
	return http.ErrUseLastResponse
}

type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Zone struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Status              string   `json:"status"`
	Paused              bool     `json:"paused"`
	Type                string   `json:"type"`
	NameServers         []string `json:"name_servers"`
	OriginalNameServers []string `json:"original_name_servers"`
	PlanName            string   `json:"plan_name"`
	PlanLegacyID        string   `json:"plan_legacy_id"`
	AccountID           string   `json:"account_id"`
	AccountName         string   `json:"account_name"`
}

type CreateZoneInput struct {
	Name      string
	Type      string
	AccountID string
}

type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type ProbeResult struct {
	Verified  bool      `json:"verified"`
	CheckedAt time.Time `json:"checked_at"`
	Accounts  []Account `json:"accounts"`
	Checks    []Check   `json:"checks"`
}

type APIError struct {
	Status  int
	Code    int
	Message string
}

func (e *APIError) Error() string {
	if e == nil || strings.TrimSpace(e.Message) == "" {
		return "cloudflare request failed"
	}
	if e.Status > 0 {
		return fmt.Sprintf("cloudflare status %d: %s", e.Status, e.Message)
	}
	return e.Message
}

func RedactToken(message, token string) string {
	token = strings.TrimSpace(token)
	if len(token) < 8 || message == "" {
		return message
	}
	return strings.ReplaceAll(message, token, "••••")
}

type envelope struct {
	Success    bool            `json:"success"`
	Errors     []apiMessage    `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		Page       int `json:"page"`
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

type apiMessage struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rawZone struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Status              string   `json:"status"`
	Paused              bool     `json:"paused"`
	Type                string   `json:"type"`
	NameServers         []string `json:"name_servers"`
	OriginalNameServers []string `json:"original_name_servers"`
	Plan                struct {
		Name     string `json:"name"`
		LegacyID string `json:"legacy_id"`
	} `json:"plan"`
	Account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

func (z rawZone) toZone() Zone {
	return Zone{
		ID:                  z.ID,
		Name:                z.Name,
		Status:              z.Status,
		Paused:              z.Paused,
		Type:                z.Type,
		NameServers:         copyStrings(z.NameServers),
		OriginalNameServers: copyStrings(z.OriginalNameServers),
		PlanName:            z.Plan.Name,
		PlanLegacyID:        z.Plan.LegacyID,
		AccountID:           z.Account.ID,
		AccountName:         z.Account.Name,
	}
}

func (c *Client) Probe(ctx context.Context, token string) (ProbeResult, error) {
	out := ProbeResult{CheckedAt: time.Now().UTC(), Accounts: []Account{}, Checks: []Check{}}
	status, env, err := c.do(ctx, token, http.MethodGet, "/user/tokens/verify", nil)
	if err != nil {
		if status == 0 {
			return ProbeResult{}, errors.New("cloudflare request failed")
		}
		return ProbeResult{}, err
	}
	var verified struct {
		Status string `json:"status"`
	}
	if len(env.Result) > 0 && string(env.Result) != "null" {
		_ = json.Unmarshal(env.Result, &verified)
	}
	if !strings.EqualFold(strings.TrimSpace(verified.Status), "active") {
		state := strings.TrimSpace(verified.Status)
		if state == "" {
			state = "unknown"
		}
		return ProbeResult{}, &APIError{Status: status, Message: "token status is " + state}
	}
	out.Verified = true
	out.Checks = append(out.Checks, Check{Name: "token.verify", OK: true, Status: status})

	accounts, accErr := c.ListAccounts(ctx, token)
	if accErr != nil {
		out.Checks = append(out.Checks, checkFromErr("accounts.read", accErr))
	} else {
		out.Checks = append(out.Checks, Check{Name: "accounts.read", OK: true, Status: http.StatusOK})
	}
	if len(accounts) == 0 {
		members, memberErr := c.ListMemberships(ctx, token)
		if memberErr != nil {
			out.Checks = append(out.Checks, checkFromErr("memberships.read", memberErr))
		} else if len(members) > 0 {
			accounts = members
			out.Checks = append(out.Checks, Check{Name: "memberships.read", OK: true, Status: http.StatusOK})
		}
	}
	out.Accounts = accounts

	zoneID, zoneErr := c.firstZoneID(ctx, token)
	if zoneErr != nil {
		out.Checks = append(out.Checks, checkFromErr("zones.read", zoneErr))
		return out, nil
	}
	out.Checks = append(out.Checks, Check{Name: "zones.read", OK: true, Status: http.StatusOK})
	if zoneID == "" {
		for _, name := range []string{"dns.read", "ssl.read", "security_level.read", "cache_rules.read", "waf.read"} {
			out.Checks = append(out.Checks, Check{Name: name, Detail: "no zone"})
		}
		return out, nil
	}
	escaped := url.PathEscape(zoneID)
	checks := []struct {
		name string
		path string
	}{
		{"dns.read", "/zones/" + escaped + "/dns_records?per_page=1"},
		{"ssl.read", "/zones/" + escaped + "/settings/ssl"},
		{"security_level.read", "/zones/" + escaped + "/settings/security_level"},
		{"cache_rules.read", "/zones/" + escaped + "/rulesets/phases/http_request_cache_settings/entrypoint"},
		{"waf.read", "/zones/" + escaped + "/rulesets/phases/http_request_firewall_custom/entrypoint"},
	}
	for _, item := range checks {
		out.Checks = append(out.Checks, c.readCheck(ctx, token, item.name, item.path))
	}
	return out, nil
}

func (c *Client) ListAccounts(ctx context.Context, token string) ([]Account, error) {
	_, env, err := c.do(ctx, token, http.MethodGet, "/accounts?per_page=50", nil)
	if err != nil {
		return nil, err
	}
	if len(env.Result) == 0 || string(env.Result) == "null" {
		return []Account{}, nil
	}
	var accounts []Account
	if err := json.Unmarshal(env.Result, &accounts); err != nil {
		return nil, errors.New("cloudflare account list was not json")
	}
	if accounts == nil {
		accounts = []Account{}
	}
	return accounts, nil
}

func (c *Client) ListMemberships(ctx context.Context, token string) ([]Account, error) {
	_, env, err := c.do(ctx, token, http.MethodGet, "/memberships?per_page=50", nil)
	if err != nil {
		return nil, err
	}
	if len(env.Result) == 0 || string(env.Result) == "null" {
		return []Account{}, nil
	}
	var rows []struct {
		Account Account `json:"account"`
	}
	if err := json.Unmarshal(env.Result, &rows); err != nil {
		return nil, errors.New("cloudflare membership list was not json")
	}
	out := make([]Account, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Account.ID == "" || seen[row.Account.ID] {
			continue
		}
		seen[row.Account.ID] = true
		out = append(out, row.Account)
	}
	return out, nil
}

func (c *Client) ListZones(ctx context.Context, token string) ([]Zone, error) {
	all := make([]Zone, 0)
	for page := 1; page <= maxZonePages; page++ {
		path := fmt.Sprintf("/zones?page=%d&per_page=%d", page, zonePageSize)
		_, env, err := c.do(ctx, token, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		batch, err := decodeZones(env.Result)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 {
			return all, nil
		}
		if env.ResultInfo.TotalPages > 0 && page >= env.ResultInfo.TotalPages {
			return all, nil
		}
		if env.ResultInfo.TotalPages == 0 && len(batch) < zonePageSize {
			return all, nil
		}
		if page == maxZonePages && (env.ResultInfo.TotalPages > page || len(batch) == zonePageSize) {
			return nil, errZoneListTruncated
		}
	}
	return nil, errZoneListTruncated
}

func (c *Client) CreateZone(ctx context.Context, token string, in CreateZoneInput) (Zone, error) {
	body := map[string]any{
		"name": in.Name,
		"type": in.Type,
		"account": map[string]string{
			"id": in.AccountID,
		},
	}
	_, env, err := c.do(ctx, token, http.MethodPost, "/zones", body)
	if err != nil {
		return Zone{}, err
	}
	var raw rawZone
	if len(env.Result) == 0 || string(env.Result) == "null" {
		return Zone{}, errors.New("cloudflare did not return a zone")
	}
	if err := json.Unmarshal(env.Result, &raw); err != nil {
		return Zone{}, errors.New("cloudflare zone response was not json")
	}
	return raw.toZone(), nil
}

func (c *Client) firstZoneID(ctx context.Context, token string) (string, error) {
	_, env, err := c.do(ctx, token, http.MethodGet, "/zones?per_page=1", nil)
	if err != nil {
		return "", err
	}
	batch, err := decodeZones(env.Result)
	if err != nil {
		return "", err
	}
	if len(batch) == 0 {
		return "", nil
	}
	return batch[0].ID, nil
}

func (c *Client) readCheck(ctx context.Context, token, name, path string) Check {
	status, _, err := c.do(ctx, token, http.MethodGet, path, nil)
	if err == nil {
		return Check{Name: name, OK: true, Status: status}
	}
	return checkFromErr(name, err)
}

func checkFromErr(name string, err error) Check {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return Check{Name: name, OK: false, Status: apiErr.Status, Detail: apiErr.Message}
	}
	return Check{Name: name, OK: false, Detail: "request failed"}
}

func decodeZones(raw json.RawMessage) ([]Zone, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []Zone{}, nil
	}
	var batch []rawZone
	if err := json.Unmarshal(raw, &batch); err != nil {
		return nil, errors.New("cloudflare zone list was not json")
	}
	out := make([]Zone, 0, len(batch))
	for _, item := range batch {
		out = append(out, item.toZone())
	}
	return out, nil
}

func (c *Client) do(ctx context.Context, token, method, path string, body any) (int, envelope, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return 0, envelope{}, errors.New("missing token")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, envelope{}, err
		}
		reader = bytes.NewReader(raw)
	}
	endpoint := strings.TrimRight(c.baseURL(), "/") + path
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return 0, envelope{}, errors.New("cloudflare request failed")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, envelope{}, errors.New("cloudflare request failed")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, envelope{}, errors.New("cloudflare request failed")
	}
	var env envelope
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			return resp.StatusCode, envelope{}, &APIError{Status: resp.StatusCode, Message: "cloudflare response was not json"}
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !env.Success {
		msg := firstMessage(env)
		if msg == "" {
			msg = "cloudflare request failed"
		}
		return resp.StatusCode, env, &APIError{
			Status:  resp.StatusCode,
			Code:    firstCode(env),
			Message: RedactToken(msg, token),
		}
	}
	return resp.StatusCode, env, nil
}

func (c *Client) baseURL() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return DefaultBaseURL
	}
	return c.BaseURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: refuseRedirect}
}

func firstMessage(env envelope) string {
	if len(env.Errors) == 0 {
		return ""
	}
	return strings.TrimSpace(env.Errors[0].Message)
}

func firstCode(env envelope) int {
	if len(env.Errors) == 0 {
		return 0
	}
	return env.Errors[0].Code
}

func copyStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}
