package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// maxCacheRules stops a runaway ruleset. It is not a Cloudflare plan quota.
var maxCacheRules = 300

const maxCacheEdgeTTL = 31536000

var (
	ErrCacheRuleNotFound = errors.New("cache rule not found")
	ErrCacheRuleLocked   = errors.New("cache rule is not editable here")
	errCacheListTooLarge = errors.New("cloudflare cache rule list stopped before the last rule")
)

type CacheRule struct {
	ID          string
	Description string
	Expression  string
	Enabled     bool
	Cache       *bool
	EdgeTTL     int
	BrowserMode string
	BrowserTTL  int
	Editable    bool
}

type CacheList struct {
	RulesetID string
	Rules     []CacheRule
}

type CacheRuleInput struct {
	Description string
	Expression  string
	Enabled     bool
	Cache       bool
	EdgeTTL     int
	BrowserMode string
	BrowserTTL  int
}

type PurgeInput struct {
	Everything bool
	Files      []string
}

type rawCacheRule struct {
	ID               string          `json:"id"`
	Description      string          `json:"description"`
	Expression       string          `json:"expression"`
	Enabled          *bool           `json:"enabled"`
	Action           string          `json:"action"`
	ActionParameters json.RawMessage `json:"action_parameters"`
}

func (c *Client) ListCacheRules(ctx context.Context, token, zoneID string) (CacheList, error) {
	env, err := c.readCacheEntrypoint(ctx, token, zoneID)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return CacheList{Rules: []CacheRule{}}, nil
		}
		return CacheList{}, err
	}
	return decodeCacheList(env.Result)
}

func (c *Client) CreateCacheRule(ctx context.Context, token, zoneID string, in CacheRuleInput) (CacheRule, error) {
	if err := validateCacheInput(in); err != nil {
		return CacheRule{}, err
	}
	list, err := c.ListCacheRules(ctx, token, zoneID)
	if err != nil {
		return CacheRule{}, err
	}
	body := cacheRuleBody(in)
	zoneID = strings.TrimSpace(zoneID)
	var env envelope
	if list.RulesetID == "" {
		env, err = c.writeCache(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets", map[string]any{
			"name":  "cache rules",
			"kind":  "zone",
			"phase": "http_request_cache_settings",
			"rules": []any{body},
		})
	} else {
		env, err = c.writeCache(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(list.RulesetID)+"/rules", body)
	}
	if err != nil {
		return CacheRule{}, err
	}
	return decodeCacheWriteResult(env.Result)
}

func (c *Client) UpdateCacheRule(ctx context.Context, token, zoneID, ruleID string, in CacheRuleInput) (CacheRule, error) {
	if err := validateCacheInput(in); err != nil {
		return CacheRule{}, err
	}
	list, err := c.ListCacheRules(ctx, token, zoneID)
	if err != nil {
		return CacheRule{}, err
	}
	current, ok := findCacheRule(list, ruleID)
	if !ok {
		return CacheRule{}, ErrCacheRuleNotFound
	}
	if !current.Editable || list.RulesetID == "" {
		return CacheRule{}, ErrCacheRuleLocked
	}
	env, err := c.writeCache(ctx, token, http.MethodPatch, cacheRulePath(zoneID, list.RulesetID, ruleID), cacheRuleBody(in))
	if err != nil {
		return CacheRule{}, err
	}
	return decodeCacheWriteResult(env.Result)
}

func (c *Client) DeleteCacheRule(ctx context.Context, token, zoneID, ruleID string) error {
	list, err := c.ListCacheRules(ctx, token, zoneID)
	if err != nil {
		return err
	}
	if _, ok := findCacheRule(list, ruleID); !ok || list.RulesetID == "" {
		return ErrCacheRuleNotFound
	}
	_, err = c.writeCache(ctx, token, http.MethodDelete, cacheRulePath(zoneID, list.RulesetID, ruleID), nil)
	return err
}

func (c *Client) PurgeCache(ctx context.Context, token, zoneID string, in PurgeInput) error {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return errors.New("missing zone")
	}
	var body any
	switch {
	case in.Everything && len(in.Files) == 0:
		body = map[string]bool{"purge_everything": true}
	case !in.Everything && len(in.Files) > 0:
		body = map[string]any{"files": append([]string(nil), in.Files...)}
	default:
		return errors.New("invalid purge")
	}
	_, err := c.writeCache(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/purge_cache", body)
	return err
}

func (c *Client) readCacheEntrypoint(ctx context.Context, token, zoneID string) (envelope, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return envelope{}, errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/rulesets/phases/http_request_cache_settings/entrypoint"
	_, env, err := c.do(ctx, token, http.MethodGet, path, nil)
	return env, err
}

func (c *Client) writeCache(ctx context.Context, token, method, path string, body any) (envelope, error) {
	_, env, err := c.do(ctx, token, method, path, body)
	return env, err
}

func cacheRulePath(zoneID, rulesetID, ruleID string) string {
	return "/zones/" + url.PathEscape(strings.TrimSpace(zoneID)) + "/rulesets/" + url.PathEscape(strings.TrimSpace(rulesetID)) + "/rules/" + url.PathEscape(strings.TrimSpace(ruleID))
}

func cacheRuleBody(in CacheRuleInput) map[string]any {
	params := map[string]any{"cache": in.Cache}
	if in.Cache {
		if in.EdgeTTL > 0 {
			params["edge_ttl"] = map[string]any{"mode": "override_origin", "default": in.EdgeTTL}
		}
		switch in.BrowserMode {
		case "bypass":
			params["browser_ttl"] = map[string]any{"mode": "bypass"}
		case "override":
			params["browser_ttl"] = map[string]any{"mode": "override_origin", "default": in.BrowserTTL}
		}
	}
	body := map[string]any{
		"action":            "set_cache_settings",
		"expression":        in.Expression,
		"enabled":           in.Enabled,
		"action_parameters": params,
	}
	if strings.TrimSpace(in.Description) != "" {
		body["description"] = strings.TrimSpace(in.Description)
	}
	return body
}

func validateCacheInput(in CacheRuleInput) error {
	expression := strings.TrimSpace(in.Expression)
	if expression == "" || len(expression) > 4096 || len(in.Description) > 512 {
		return errors.New("invalid cache rule")
	}
	if in.EdgeTTL < 0 || in.EdgeTTL > maxCacheEdgeTTL || in.BrowserTTL < 0 || in.BrowserTTL > maxCacheEdgeTTL {
		return errors.New("invalid cache rule")
	}
	switch in.BrowserMode {
	case "", "bypass", "override":
	default:
		return errors.New("invalid cache rule")
	}
	if in.BrowserMode != "override" && in.BrowserTTL != 0 {
		return errors.New("invalid cache rule")
	}
	return nil
}

func findCacheRule(list CacheList, ruleID string) (CacheRule, bool) {
	ruleID = strings.TrimSpace(ruleID)
	for _, item := range list.Rules {
		if item.ID == ruleID {
			return item, true
		}
	}
	return CacheRule{}, false
}

func decodeCacheList(raw json.RawMessage) (CacheList, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return CacheList{Rules: []CacheRule{}}, nil
	}
	var parsed struct {
		ID    string         `json:"id"`
		Rules []rawCacheRule `json:"rules"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return CacheList{}, errors.New("cloudflare cache rule list was not json")
	}
	if len(parsed.Rules) > maxCacheRules {
		return CacheList{}, &APIError{Message: errCacheListTooLarge.Error()}
	}
	rules := make([]CacheRule, 0, len(parsed.Rules))
	for _, item := range parsed.Rules {
		rules = append(rules, interpretCacheRule(item))
	}
	return CacheList{RulesetID: parsed.ID, Rules: rules}, nil
}

func decodeCacheWriteResult(raw json.RawMessage) (CacheRule, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return CacheRule{}, errors.New("cloudflare did not return a cache rule")
	}
	var probe struct {
		Action string            `json:"action"`
		Rules  []json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return CacheRule{}, errors.New("cloudflare cache rule was not json")
	}
	if probe.Action == "" && probe.Rules != nil {
		if len(probe.Rules) == 0 {
			return CacheRule{}, errors.New("cloudflare did not return a cache rule")
		}
		var item rawCacheRule
		if err := json.Unmarshal(probe.Rules[len(probe.Rules)-1], &item); err != nil {
			return CacheRule{}, errors.New("cloudflare cache rule was not json")
		}
		return interpretCacheRule(item), nil
	}
	var item rawCacheRule
	if err := json.Unmarshal(raw, &item); err != nil {
		return CacheRule{}, errors.New("cloudflare cache rule was not json")
	}
	if item.ID == "" && item.Action == "" {
		return CacheRule{}, errors.New("cloudflare did not return a cache rule")
	}
	return interpretCacheRule(item), nil
}

func interpretCacheRule(raw rawCacheRule) CacheRule {
	enabled := true
	if raw.Enabled != nil {
		enabled = *raw.Enabled
	}
	rule := CacheRule{
		ID:          raw.ID,
		Description: raw.Description,
		Expression:  raw.Expression,
		Enabled:     enabled,
		BrowserMode: "respect_origin",
		Editable:    raw.Action == "set_cache_settings",
	}
	if len(raw.ActionParameters) == 0 || string(raw.ActionParameters) == "null" {
		return rule
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw.ActionParameters, &fields); err != nil {
		rule.Editable = false
		return rule
	}
	for key := range fields {
		if key != "cache" && key != "edge_ttl" && key != "browser_ttl" {
			rule.Editable = false
		}
	}
	if rawCache, ok := fields["cache"]; ok {
		var cache bool
		if err := json.Unmarshal(rawCache, &cache); err != nil {
			rule.Editable = false
		} else {
			rule.Cache = &cache
		}
	}
	if rawEdge, ok := fields["edge_ttl"]; ok {
		mode, seconds, simple := simpleCacheTTL(rawEdge, map[string]bool{"respect_origin": true, "override_origin": true})
		if !simple {
			rule.Editable = false
		}
		if mode == "override_origin" {
			rule.EdgeTTL = seconds
		}
	}
	if rawBrowser, ok := fields["browser_ttl"]; ok {
		mode, seconds, simple := simpleCacheTTL(rawBrowser, map[string]bool{
			"respect_origin": true, "bypass": true, "override_origin": true,
		})
		if !simple {
			rule.Editable = false
			rule.BrowserMode = mode
		} else {
			switch mode {
			case "bypass":
				rule.BrowserMode = "bypass"
			case "override_origin":
				rule.BrowserMode = "override"
				rule.BrowserTTL = seconds
			default:
				rule.BrowserMode = "respect_origin"
			}
		}
	}
	if raw.Action != "set_cache_settings" {
		rule.Editable = false
	}
	return rule
}

func simpleCacheTTL(raw json.RawMessage, allowed map[string]bool) (string, int, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", 0, false
	}
	for key := range fields {
		if key != "mode" && key != "default" {
			return "", 0, false
		}
	}
	var parsed struct {
		Mode    string `json:"mode"`
		Default int    `json:"default"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", 0, false
	}
	if !allowed[parsed.Mode] {
		return parsed.Mode, parsed.Default, false
	}
	return parsed.Mode, parsed.Default, true
}
