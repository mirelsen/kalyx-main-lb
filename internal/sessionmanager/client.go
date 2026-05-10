package sessionmanager

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(baseURL, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	base := strings.TrimSpace(strings.TrimRight(baseURL, "/"))
	return &Client{
		baseURL: base,
		token:   strings.TrimSpace(token),
		http: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // internal token-auth channel
			},
		},
	}
}

func (c *Client) Enabled() bool {
	return c != nil && c.baseURL != "" && c.token != ""
}

func (c *Client) OpenOrRefresh(ctx context.Context, in OpenOrRefreshInput) (OpenOrRefreshResult, error) {
	var out OpenOrRefreshResult
	if !c.Enabled() {
		return out, fmt.Errorf("session manager disabled")
	}
	ttlSec := int(in.TTL / time.Second)
	if ttlSec <= 0 {
		ttlSec = 15
	}
	payload := map[string]any{
		"line_id":                  in.LineID,
		"stream_id":                strings.TrimSpace(in.StreamID),
		"session_id":               strings.TrimSpace(in.SessionID),
		"client_ip":                strings.TrimSpace(in.ClientIP),
		"user_agent":               strings.TrimSpace(in.UserAgent),
		"lb_id":                    strings.TrimSpace(in.LBID),
		"max_connections":          in.MaxConnections,
		"ttl_seconds":              ttlSec,
		"absolute_timeout_seconds": int(in.AbsoluteTimeout / time.Second),
		"kickout_block_seconds":    int(in.KickoutBlock / time.Second),
	}
	if err := c.doJSON(ctx, http.MethodPost, "/open-or-refresh", payload, &out); err != nil {
		return OpenOrRefreshResult{}, err
	}
	return out, nil
}

func (c *Client) CloseSession(ctx context.Context, lineID int64, sessionID string) (int, error) {
	if !c.Enabled() {
		return 0, fmt.Errorf("session manager disabled")
	}
	payload := map[string]any{
		"line_id":    lineID,
		"session_id": strings.TrimSpace(sessionID),
	}
	var resp struct {
		ActiveCount int `json:"active_count"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/close", payload, &resp); err != nil {
		return 0, err
	}
	if resp.ActiveCount < 0 {
		resp.ActiveCount = 0
	}
	return resp.ActiveCount, nil
}

func (c *Client) Counts(ctx context.Context, lineIDs []int64) (map[int64]int, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("session manager disabled")
	}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return map[int64]int{}, nil
	}
	q := make([]string, 0, len(clean))
	for _, lineID := range clean {
		q = append(q, strconv.FormatInt(lineID, 10))
	}
	path := "/counts?line_ids=" + neturl.QueryEscape(strings.Join(q, ","))
	var resp struct {
		Counts map[string]int `json:"counts"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	out := map[int64]int{}
	for key, value := range resp.Counts {
		lineID, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if err != nil || lineID <= 0 {
			continue
		}
		if value < 0 {
			value = 0
		}
		out[lineID] = value
	}
	return out, nil
}

func (c *Client) Presence(ctx context.Context, lineIDs []int64) (map[int64]PresenceEntry, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("session manager disabled")
	}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return map[int64]PresenceEntry{}, nil
	}
	q := make([]string, 0, len(clean))
	for _, lineID := range clean {
		q = append(q, strconv.FormatInt(lineID, 10))
	}
	path := "/presence?line_ids=" + neturl.QueryEscape(strings.Join(q, ","))
	var resp struct {
		Presence map[string]PresenceEntry `json:"presence"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	out := map[int64]PresenceEntry{}
	for key, item := range resp.Presence {
		lineID, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if err != nil || lineID <= 0 {
			continue
		}
		item.LineID = lineID
		if item.ActiveCount < 0 {
			item.ActiveCount = 0
		}
		item.Online = item.ActiveCount > 0
		out[lineID] = item
	}
	return out, nil
}

func (c *Client) Slots(ctx context.Context, lineIDs []int64) (map[int64][]ConnectionSlot, error) {
	if !c.Enabled() {
		return nil, fmt.Errorf("session manager disabled")
	}
	clean := uniquePositiveLineIDs(lineIDs)
	if len(clean) == 0 {
		return map[int64][]ConnectionSlot{}, nil
	}
	q := make([]string, 0, len(clean))
	for _, lineID := range clean {
		q = append(q, strconv.FormatInt(lineID, 10))
	}
	path := "/slots?line_ids=" + neturl.QueryEscape(strings.Join(q, ","))
	var resp struct {
		Slots map[string][]ConnectionSlot `json:"slots"`
	}
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	out := map[int64][]ConnectionSlot{}
	for key, items := range resp.Slots {
		lineID, err := strconv.ParseInt(strings.TrimSpace(key), 10, 64)
		if err != nil || lineID <= 0 {
			continue
		}
		for idx := range items {
			items[idx].LineID = lineID
			items[idx].SessionID = strings.TrimSpace(items[idx].SessionID)
			items[idx].StreamID = strings.TrimSpace(items[idx].StreamID)
			items[idx].ClientIP = strings.TrimSpace(items[idx].ClientIP)
			items[idx].UserAgent = strings.TrimSpace(items[idx].UserAgent)
			items[idx].LBID = strings.TrimSpace(items[idx].LBID)
		}
		out[lineID] = items
	}
	return out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, requestBody any, out any) error {
	fullURL := c.baseURL + path
	var bodyReader *bytes.Reader
	if requestBody == nil {
		bodyReader = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(requestBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("session manager http %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return err
	}
	return nil
}
