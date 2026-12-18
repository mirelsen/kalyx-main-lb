package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type ZoneAnalytics struct {
	Requests       int64
	Bytes          int64
	Threats        int64
	CachedRequests int64
	Uniques        int64
	FirewallEvents int64
	FirewallOK     bool
	Window         string
}

const httpStatsQuery = `query($zone:String!,$start:Date!,$end:Date!){viewer{zones(filter:{zoneTag:$zone}){httpRequests1dGroups(limit:2,filter:{date_geq:$start,date_lt:$end}){sum{requests bytes threats cachedRequests}uniq{uniques}}}}}`

const firewallStatsQuery = `query($zone:String!,$since:Time!,$until:Time!){viewer{zones(filter:{zoneTag:$zone}){firewallEventsAdaptiveGroups(limit:1,filter:{datetime_geq:$since,datetime_lt:$until}){count}}}}`

func (c *Client) ZoneAnalytics(ctx context.Context, token, zoneID string) (ZoneAnalytics, error) {
	zoneID = strings.TrimSpace(strings.ToLower(zoneID))
	if !validZoneTag(zoneID) {
		return ZoneAnalytics{}, &APIError{Message: "invalid zone"}
	}
	now := time.Now().UTC()
	start := now.Add(-24 * time.Hour).Format("2006-01-02")
	end := now.Add(24 * time.Hour).Format("2006-01-02")
	raw, err := c.graphql(ctx, token, httpStatsQuery, map[string]any{
		"zone":  zoneID,
		"start": start,
		"end":   end,
	})
	if err != nil {
		return ZoneAnalytics{}, err
	}
	out := ZoneAnalytics{Window: start + ".." + now.Format("2006-01-02")}
	var httpBody struct {
		Viewer struct {
			Zones []struct {
				Groups []struct {
					Sum struct {
						Requests float64 `json:"requests"`
						Bytes    float64 `json:"bytes"`
						Threats  float64 `json:"threats"`
						Cached   float64 `json:"cachedRequests"`
					} `json:"sum"`
					Uniq struct {
						Uniques float64 `json:"uniques"`
					} `json:"uniq"`
				} `json:"httpRequests1dGroups"`
			} `json:"zones"`
		} `json:"viewer"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &httpBody); err != nil {
			return ZoneAnalytics{}, &APIError{Message: "cloudflare response was not json"}
		}
	}
	for _, zone := range httpBody.Viewer.Zones {
		for _, group := range zone.Groups {
			out.Requests += int64(group.Sum.Requests)
			out.Bytes += int64(group.Sum.Bytes)
			out.Threats += int64(group.Sum.Threats)
			out.CachedRequests += int64(group.Sum.Cached)
			out.Uniques += int64(group.Uniq.Uniques)
		}
	}
	firewall, ferr := c.graphql(ctx, token, firewallStatsQuery, map[string]any{
		"zone":  zoneID,
		"since": now.Add(-24 * time.Hour).Format(time.RFC3339),
		"until": now.Format(time.RFC3339),
	})
	if ferr == nil {
		var fwBody struct {
			Viewer struct {
				Zones []struct {
					Groups []struct {
						Count float64 `json:"count"`
					} `json:"firewallEventsAdaptiveGroups"`
				} `json:"zones"`
			} `json:"viewer"`
		}
		if len(firewall) > 0 && string(firewall) != "null" && json.Unmarshal(firewall, &fwBody) == nil {
			for _, zone := range fwBody.Viewer.Zones {
				for _, group := range zone.Groups {
					out.FirewallEvents += int64(group.Count)
				}
			}
			out.FirewallOK = true
		}
	}
	return out, nil
}

func validZoneTag(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func (c *Client) graphql(ctx context.Context, token, query string, vars map[string]any) (json.RawMessage, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("missing token")
	}
	rawBody, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(c.baseURL(), "/") + "/graphql"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return nil, errors.New("cloudflare request failed")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, errors.New("cloudflare request failed")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, errors.New("cloudflare request failed")
	}
	var payload struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, &APIError{Status: resp.StatusCode, Message: "cloudflare response was not json"}
		}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || (len(payload.Errors) > 0 && (len(payload.Data) == 0 || string(payload.Data) == "null")) {
		msg := "cloudflare request failed"
		if len(payload.Errors) > 0 && strings.TrimSpace(payload.Errors[0].Message) != "" {
			msg = payload.Errors[0].Message
		}
		return nil, &APIError{Status: resp.StatusCode, Message: RedactToken(msg, token)}
	}
	return payload.Data, nil
}
