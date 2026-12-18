package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

const (
	PhaseFirewallCustom = "http_request_firewall_custom"
	PhaseRateLimit      = "http_ratelimit"
)

// maxCustomRules and maxRateRules stop a runaway ruleset. They are not plan quotas.
var (
	maxCustomRules = 1000
	maxRateRules   = 100
)

var (
	ErrFirewallRuleNotFound = errors.New("firewall rule not found")
	ErrFirewallRuleLocked   = errors.New("firewall rule is not editable here")
	errFirewallListTooLarge = errors.New("cloudflare firewall rule list stopped before the last rule")
)

var securityLevels = map[string]bool{
	"off": true, "essentially_off": true, "low": true, "medium": true, "high": true, "under_attack": true,
}

var firewallActions = map[string]bool{
	"block": true, "managed_challenge": true, "js_challenge": true, "challenge": true,
}

var ratePeriods = map[int]bool{
	10: true, 15: true, 20: true, 30: true, 40: true, 45: true, 60: true, 90: true, 120: true,
	180: true, 240: true, 300: true, 480: true, 600: true, 900: true, 1200: true, 1800: true,
	2400: true, 3600: true, 65535: true, 86400: true,
}

type SecurityLevel struct {
	Level    string
	Editable bool
}

type FirewallRule struct {
	ID          string
	Description string
	Expression  string
	Action      string
	Enabled     bool
	Editable    bool
	Period      int
	Requests    int
	Mitigation  int
}

type FirewallList struct {
	RulesetID string
	Rules     []FirewallRule
}

type FirewallRuleInput struct {
	Description string
	Expression  string
	Action      string
	Enabled     bool
	Period      int
	Requests    int
	Mitigation  int
	Rate        bool
}

type rawFirewallRule struct {
	ID               string          `json:"id"`
	Description      string          `json:"description"`
	Expression       string          `json:"expression"`
	Enabled          *bool           `json:"enabled"`
	Action           string          `json:"action"`
	ActionParameters json.RawMessage `json:"action_parameters"`
}

func (c *Client) GetSecurityLevel(ctx context.Context, token, zoneID string) (SecurityLevel, error) {
	setting, err := c.readZoneSetting(ctx, token, zoneID, "security_level")
	if err != nil {
		return SecurityLevel{}, err
	}
	return SecurityLevel{Level: strings.ToLower(strings.TrimSpace(setting.Value)), Editable: setting.Editable}, nil
}

func (c *Client) SetSecurityLevel(ctx context.Context, token, zoneID, level string) error {
	level = strings.ToLower(strings.TrimSpace(level))
	if !securityLevels[level] {
		return errors.New("invalid security level")
	}
	_, err := c.patchZoneSetting(ctx, token, zoneID, "security_level", level)
	return err
}

func (c *Client) ListFirewallRules(ctx context.Context, token, zoneID, phase string) (FirewallList, error) {
	if !firewallPhaseOK(phase) {
		return FirewallList{}, errors.New("invalid firewall phase")
	}
	env, err := c.readFirewallEntrypoint(ctx, token, zoneID, phase)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return FirewallList{Rules: []FirewallRule{}}, nil
		}
		return FirewallList{}, err
	}
	return decodeFirewallList(env.Result, phase)
}

func (c *Client) CreateFirewallRule(ctx context.Context, token, zoneID, phase string, in FirewallRuleInput) (FirewallRule, error) {
	if err := validateFirewallInput(phase, in); err != nil {
		return FirewallRule{}, err
	}
	list, err := c.ListFirewallRules(ctx, token, zoneID, phase)
	if err != nil {
		return FirewallRule{}, err
	}
	body := firewallRuleBody(in)
	zoneID = strings.TrimSpace(zoneID)
	var env envelope
	if list.RulesetID == "" {
		env, err = c.writeFirewall(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets", map[string]any{
			"name":  firewallRulesetName(phase),
			"kind":  "zone",
			"phase": phase,
			"rules": []any{body},
		})
	} else {
		env, err = c.writeFirewall(ctx, token, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/rulesets/"+url.PathEscape(list.RulesetID)+"/rules", body)
	}
	if err != nil {
		return FirewallRule{}, err
	}
	return decodeFirewallWriteResult(env.Result, phase)
}

func (c *Client) UpdateFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string, in FirewallRuleInput) (FirewallRule, error) {
	if err := validateFirewallInput(phase, in); err != nil {
		return FirewallRule{}, err
	}
	list, err := c.ListFirewallRules(ctx, token, zoneID, phase)
	if err != nil {
		return FirewallRule{}, err
	}
	current, ok := findFirewallRule(list, ruleID)
	if !ok {
		return FirewallRule{}, ErrFirewallRuleNotFound
	}
	if !current.Editable || list.RulesetID == "" {
		return FirewallRule{}, ErrFirewallRuleLocked
	}
	env, err := c.writeFirewall(ctx, token, http.MethodPatch, firewallRulePath(zoneID, list.RulesetID, ruleID), firewallRuleBody(in))
	if err != nil {
		return FirewallRule{}, err
	}
	return decodeFirewallWriteResult(env.Result, phase)
}

func (c *Client) DeleteFirewallRule(ctx context.Context, token, zoneID, phase, ruleID string) error {
	if !firewallPhaseOK(phase) {
		return errors.New("invalid firewall phase")
	}
	list, err := c.ListFirewallRules(ctx, token, zoneID, phase)
	if err != nil {
		return err
	}
	if _, ok := findFirewallRule(list, ruleID); !ok || list.RulesetID == "" {
		return ErrFirewallRuleNotFound
	}
	_, err = c.writeFirewall(ctx, token, http.MethodDelete, firewallRulePath(zoneID, list.RulesetID, ruleID), nil)
	return err
}

func (c *Client) readFirewallEntrypoint(ctx context.Context, token, zoneID, phase string) (envelope, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return envelope{}, errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/rulesets/phases/" + url.PathEscape(phase) + "/entrypoint"
	_, env, err := c.do(ctx, token, http.MethodGet, path, nil)
	return env, err
}

func (c *Client) writeFirewall(ctx context.Context, token, method, path string, body any) (envelope, error) {
	_, env, err := c.do(ctx, token, method, path, body)
	return env, err
}

func firewallPhaseOK(phase string) bool {
	return phase == PhaseFirewallCustom || phase == PhaseRateLimit
}

func firewallRulesetName(phase string) string {
	if phase == PhaseRateLimit {
		return "rate limit rules"
	}
	return "firewall custom rules"
}

func firewallRulePath(zoneID, rulesetID, ruleID string) string {
	return "/zones/" + url.PathEscape(strings.TrimSpace(zoneID)) + "/rulesets/" + url.PathEscape(strings.TrimSpace(rulesetID)) + "/rules/" + url.PathEscape(strings.TrimSpace(ruleID))
}

func firewallRuleBody(in FirewallRuleInput) map[string]any {
	body := map[string]any{
		"action":     in.Action,
		"expression": in.Expression,
		"enabled":    in.Enabled,
	}
	if strings.TrimSpace(in.Description) != "" {
		body["description"] = strings.TrimSpace(in.Description)
	}
	if in.Rate {
		rate := map[string]any{
			"characteristics":     []string{"cf.colo.id", "ip.src"},
			"period":              in.Period,
			"requests_per_period": in.Requests,
		}
		if in.Action == "block" {
			rate["mitigation_timeout"] = in.Mitigation
		}
		body["action_parameters"] = map[string]any{"ratelimit": rate}
	}
	return body
}

func validateFirewallInput(phase string, in FirewallRuleInput) error {
	if !firewallPhaseOK(phase) || !firewallActions[in.Action] {
		return errors.New("invalid firewall rule")
	}
	expression := strings.TrimSpace(in.Expression)
	if expression == "" || len(expression) > 4096 || len(in.Description) > 512 {
		return errors.New("invalid firewall rule")
	}
	if phase == PhaseRateLimit {
		if !in.Rate || !ratePeriods[in.Period] || in.Requests < 1 || in.Requests > 10000000 {
			return errors.New("invalid firewall rule")
		}
		if in.Action == "block" {
			if !ratePeriods[in.Mitigation] {
				return errors.New("invalid firewall rule")
			}
		} else if in.Mitigation != 0 {
			return errors.New("invalid firewall rule")
		}
		return nil
	}
	if in.Rate || in.Period != 0 || in.Requests != 0 || in.Mitigation != 0 {
		return errors.New("invalid firewall rule")
	}
	return nil
}

func findFirewallRule(list FirewallList, ruleID string) (FirewallRule, bool) {
	ruleID = strings.TrimSpace(ruleID)
	for _, item := range list.Rules {
		if item.ID == ruleID {
			return item, true
		}
	}
	return FirewallRule{}, false
}

func decodeFirewallList(raw json.RawMessage, phase string) (FirewallList, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return FirewallList{Rules: []FirewallRule{}}, nil
	}
	var parsed struct {
		ID    string            `json:"id"`
		Rules []rawFirewallRule `json:"rules"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return FirewallList{}, errors.New("cloudflare firewall rule list was not json")
	}
	limit := maxCustomRules
	if phase == PhaseRateLimit {
		limit = maxRateRules
	}
	if len(parsed.Rules) > limit {
		return FirewallList{}, &APIError{Message: errFirewallListTooLarge.Error()}
	}
	rules := make([]FirewallRule, 0, len(parsed.Rules))
	for _, item := range parsed.Rules {
		rules = append(rules, interpretFirewallRule(item, phase == PhaseRateLimit))
	}
	return FirewallList{RulesetID: parsed.ID, Rules: rules}, nil
}

func decodeFirewallWriteResult(raw json.RawMessage, phase string) (FirewallRule, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return FirewallRule{}, errors.New("cloudflare did not return a firewall rule")
	}
	rate := phase == PhaseRateLimit
	var probe struct {
		Action string            `json:"action"`
		Rules  []json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return FirewallRule{}, errors.New("cloudflare firewall rule was not json")
	}
	if probe.Action == "" && probe.Rules != nil {
		if len(probe.Rules) == 0 {
			return FirewallRule{}, errors.New("cloudflare did not return a firewall rule")
		}
		var item rawFirewallRule
		if err := json.Unmarshal(probe.Rules[len(probe.Rules)-1], &item); err != nil {
			return FirewallRule{}, errors.New("cloudflare firewall rule was not json")
		}
		return interpretFirewallRule(item, rate), nil
	}
	var item rawFirewallRule
	if err := json.Unmarshal(raw, &item); err != nil {
		return FirewallRule{}, errors.New("cloudflare firewall rule was not json")
	}
	if item.ID == "" && item.Action == "" {
		return FirewallRule{}, errors.New("cloudflare did not return a firewall rule")
	}
	return interpretFirewallRule(item, rate), nil
}

func interpretFirewallRule(raw rawFirewallRule, rate bool) FirewallRule {
	enabled := true
	if raw.Enabled != nil {
		enabled = *raw.Enabled
	}
	rule := FirewallRule{
		ID:          raw.ID,
		Description: raw.Description,
		Expression:  raw.Expression,
		Action:      raw.Action,
		Enabled:     enabled,
		Editable:    firewallActions[raw.Action],
	}
	if len(raw.ActionParameters) == 0 || string(raw.ActionParameters) == "null" {
		if rate {
			rule.Editable = false
		}
		return rule
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw.ActionParameters, &fields); err != nil {
		rule.Editable = false
		return rule
	}
	if !rate {
		if len(fields) > 0 {
			rule.Editable = false
		}
		return rule
	}
	for key := range fields {
		if key != "ratelimit" {
			rule.Editable = false
		}
	}
	rawRate, ok := fields["ratelimit"]
	if !ok {
		rule.Editable = false
		return rule
	}
	period, requests, mitigation, simple := simpleRateLimit(rawRate)
	rule.Period = period
	rule.Requests = requests
	rule.Mitigation = mitigation
	if !simple {
		rule.Editable = false
	}
	return rule
}

func simpleRateLimit(raw json.RawMessage) (int, int, int, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return 0, 0, 0, false
	}
	for key := range fields {
		switch key {
		case "characteristics", "period", "requests_per_period", "mitigation_timeout":
		default:
			return 0, 0, 0, false
		}
	}
	var parsed struct {
		Characteristics []string `json:"characteristics"`
		Period          int      `json:"period"`
		Requests        int      `json:"requests_per_period"`
		Mitigation      int      `json:"mitigation_timeout"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, 0, 0, false
	}
	if !ipRateCounting(parsed.Characteristics) {
		return parsed.Period, parsed.Requests, parsed.Mitigation, false
	}
	return parsed.Period, parsed.Requests, parsed.Mitigation, true
}

func ipRateCounting(items []string) bool {
	if len(items) == 0 {
		return false
	}
	hasIP := false
	for _, item := range items {
		if item == "ip.src" {
			hasIP = true
			continue
		}
		if item != "cf.colo.id" {
			return false
		}
	}
	return hasIP
}
