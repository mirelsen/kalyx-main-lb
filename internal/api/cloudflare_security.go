package api

import (
	"errors"
	"net/http"
	"strings"

	"kalyx/internal/cloudflare"
)

func (s *Server) cfGetSecurity(w http.ResponseWriter, r *http.Request, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var level cloudflare.SecurityLevel
	var rules cloudflare.FirewallList
	var rates cloudflare.FirewallList
	var rulesError string
	var ratesError string
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		level, err = s.cfClient().GetSecurityLevel(r.Context(), token, zone.CFZoneID)
		if err != nil {
			return cfSecurityCallErr(token, err)
		}
		rules, err = s.cfClient().ListFirewallRules(r.Context(), token, zone.CFZoneID, cloudflare.PhaseFirewallCustom)
		if err != nil {
			rulesError = cloudflare.RedactToken(err.Error(), token)
			rules = cloudflare.FirewallList{Rules: []cloudflare.FirewallRule{}}
		}
		rates, err = s.cfClient().ListFirewallRules(r.Context(), token, zone.CFZoneID, cloudflare.PhaseRateLimit)
		if err != nil {
			ratesError = cloudflare.RedactToken(err.Error(), token)
			rates = cloudflare.FirewallList{Rules: []cloudflare.FirewallRule{}}
		}
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"level":       level.Level,
		"editable":    level.Editable,
		"rules":       cfFirewallViews(rules),
		"rules_error": rulesError,
		"rates":       cfFirewallViews(rates),
		"rates_error": ratesError,
	})
}

func (s *Server) cfPatchSecurity(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Level string `json:"level"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	level := strings.ToLower(strings.TrimSpace(req.Level))
	if !cfSecurityLevelOK(level) {
		writeCFCallErr(w, errCFSecurityLevel)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var state cloudflare.SecurityLevel
	changed := false
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		current, err := s.cfClient().GetSecurityLevel(r.Context(), token, zone.CFZoneID)
		if err != nil {
			return cfSecurityCallErr(token, err)
		}
		if current.Level == level {
			state = current
			return nil
		}
		if !current.Editable {
			return errCFSecurityLocked
		}
		if err := s.cfClient().SetSecurityLevel(r.Context(), token, zone.CFZoneID, level); err != nil {
			return cfSecurityCallErr(token, err)
		}
		current.Level = level
		state = current
		changed = true
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if changed {
		s.auditCF(r.Context(), &user, r, "CF_SECURITY_LEVEL", "cf_zone", rawID, map[string]any{
			"level":          state.Level,
			"dns_pool_write": false,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"level": state.Level, "editable": state.Editable})
}

func (s *Server) cfCreateFirewall(w http.ResponseWriter, r *http.Request, user RequestUser, rawID, phase string) {
	zoneID, in, ok := s.cfReadFirewall(w, r, rawID, phase)
	if !ok {
		return
	}
	var rule cloudflare.FirewallRule
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		rule, err = s.cfClient().CreateFirewallRule(r.Context(), token, zone.CFZoneID, phase, in)
		return cfSecurityCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, cfFirewallAuditAction("CREATE", phase), "cf_zone", rawID, cfFirewallAudit(rule))
	writeJSON(w, http.StatusOK, cfFirewallView(rule))
}

func (s *Server) cfUpdateFirewall(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRuleID, phase string) {
	zoneID, in, ok := s.cfReadFirewall(w, r, rawZoneID, phase)
	if !ok {
		return
	}
	if !cfCacheRuleIDOK(rawRuleID) {
		writeCFCallErr(w, errCFWAFRule)
		return
	}
	var rule cloudflare.FirewallRule
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		rule, err = s.cfClient().UpdateFirewallRule(r.Context(), token, zone.CFZoneID, phase, rawRuleID, in)
		return cfSecurityCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, cfFirewallAuditAction("UPDATE", phase), "cf_zone", rawZoneID, cfFirewallAudit(rule))
	writeJSON(w, http.StatusOK, cfFirewallView(rule))
}

func (s *Server) cfDeleteFirewall(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRuleID, phase string) {
	zoneID, err := parseCFID(rawZoneID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if !cfCacheRuleIDOK(rawRuleID) {
		writeCFCallErr(w, errCFWAFRule)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		err = s.cfClient().DeleteFirewallRule(r.Context(), token, zone.CFZoneID, phase, rawRuleID)
		return cfSecurityCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, cfFirewallAuditAction("DELETE", phase), "cf_zone", rawZoneID, map[string]any{
		"rule_id":        rawRuleID,
		"dns_pool_write": false,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cfReadFirewall(w http.ResponseWriter, r *http.Request, rawID, phase string) (int64, cloudflare.FirewallRuleInput, bool) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, cloudflare.FirewallRuleInput{}, false
	}
	var req struct {
		Description string `json:"description"`
		Enabled     *bool  `json:"enabled"`
		Match       string `json:"match"`
		Host        string `json:"host"`
		Path        string `json:"path"`
		Expression  string `json:"expression"`
		Action      string `json:"action"`
		Period      *int   `json:"period"`
		Requests    *int   `json:"requests"`
		Mitigation  *int   `json:"mitigation"`
	}
	if !decodeCFJSON(w, r, &req) {
		return 0, cloudflare.FirewallRuleInput{}, false
	}
	in, err := normalizeCFFirewall(phase, req.Description, req.Enabled, req.Match, req.Host, req.Path, req.Expression, req.Action, req.Period, req.Requests, req.Mitigation)
	if err != nil {
		writeCFCallErr(w, err)
		return 0, cloudflare.FirewallRuleInput{}, false
	}
	if !s.cfModuleOn(w, r) {
		return 0, cloudflare.FirewallRuleInput{}, false
	}
	return zoneID, in, true
}

func normalizeCFFirewall(phase, description string, enabled *bool, match, host, path, expression, action string, period, requests, mitigation *int) (cloudflare.FirewallRuleInput, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "block" && action != "managed_challenge" && action != "js_challenge" && action != "challenge" {
		return cloudflare.FirewallRuleInput{}, errCFWAFRule
	}
	expr, err := cfSecurityExpression(match, host, path, expression)
	if err != nil {
		return cloudflare.FirewallRuleInput{}, err
	}
	in := cloudflare.FirewallRuleInput{
		Description: strings.TrimSpace(description),
		Expression:  expr,
		Action:      action,
		Enabled:     enabled == nil || *enabled,
		Rate:        phase == cloudflare.PhaseRateLimit,
	}
	if len(in.Description) > 512 {
		return cloudflare.FirewallRuleInput{}, errCFWAFRule
	}
	if phase == cloudflare.PhaseRateLimit {
		if period == nil || requests == nil || *requests < 1 || *requests > 10000000 || !cfRatePeriodOK(*period) {
			return cloudflare.FirewallRuleInput{}, errCFWAFRule
		}
		in.Period = *period
		in.Requests = *requests
		if action == "block" {
			if mitigation == nil || !cfRatePeriodOK(*mitigation) {
				return cloudflare.FirewallRuleInput{}, errCFWAFRule
			}
			in.Mitigation = *mitigation
		} else if mitigation != nil && *mitigation != 0 {
			return cloudflare.FirewallRuleInput{}, errCFWAFRule
		}
		return in, nil
	}
	if period != nil || requests != nil || mitigation != nil {
		return cloudflare.FirewallRuleInput{}, errCFWAFRule
	}
	return in, nil
}

func cfSecurityExpression(match, host, path, expression string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(match)) {
	case "path":
		path = strings.TrimSpace(path)
		if len(path) < 2 || len(path) > 512 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\"\\\r\n") {
			return "", errCFWAFRule
		}
		return `(starts_with(http.request.uri.path, "` + path + `"))`, nil
	case "host":
		host = strings.ToLower(strings.TrimSpace(host))
		if !cfCacheHostOK(host) {
			return "", errCFWAFRule
		}
		return `(http.host eq "` + host + `")`, nil
	case "verified_bot":
		return "(cf.bot_management.verified_bot)", nil
	case "not_verified_bot":
		return "(not cf.bot_management.verified_bot)", nil
	case "custom":
		expression = strings.TrimSpace(expression)
		if expression == "" || len(expression) > 4096 {
			return "", errCFWAFRule
		}
		return expression, nil
	default:
		return "", errCFWAFRule
	}
}

func cfSecurityLevelOK(level string) bool {
	switch level {
	case "off", "essentially_off", "low", "medium", "high", "under_attack":
		return true
	default:
		return false
	}
}

func cfRatePeriodOK(value int) bool {
	switch value {
	case 10, 15, 20, 30, 40, 45, 60, 90, 120, 180, 240, 300, 480, 600, 900, 1200, 1800, 2400, 3600, 65535, 86400:
		return true
	default:
		return false
	}
}

func cfSecurityCallErr(token string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, cloudflare.ErrFirewallRuleNotFound) {
		return errCFWAFMissing
	}
	if errors.Is(err, cloudflare.ErrFirewallRuleLocked) {
		return errCFWAFLocked
	}
	return &cloudflare.APIError{Message: cloudflare.RedactToken(err.Error(), token)}
}

func cfFirewallViews(list cloudflare.FirewallList) []map[string]any {
	rules := make([]map[string]any, 0, len(list.Rules))
	for _, item := range list.Rules {
		rules = append(rules, cfFirewallView(item))
	}
	return rules
}

func cfFirewallView(rule cloudflare.FirewallRule) map[string]any {
	return map[string]any{
		"id":          rule.ID,
		"description": rule.Description,
		"expression":  rule.Expression,
		"action":      rule.Action,
		"enabled":     rule.Enabled,
		"editable":    rule.Editable,
		"period":      rule.Period,
		"requests":    rule.Requests,
		"mitigation":  rule.Mitigation,
	}
}

func cfFirewallAudit(rule cloudflare.FirewallRule) map[string]any {
	return map[string]any{
		"description":    rule.Description,
		"expression":     rule.Expression,
		"action":         rule.Action,
		"enabled":        rule.Enabled,
		"period":         rule.Period,
		"requests":       rule.Requests,
		"mitigation":     rule.Mitigation,
		"dns_pool_write": false,
	}
}

func cfFirewallAuditAction(kind, phase string) string {
	if phase == cloudflare.PhaseRateLimit {
		return "CF_RATE_RULE_" + kind
	}
	return "CF_WAF_RULE_" + kind
}
