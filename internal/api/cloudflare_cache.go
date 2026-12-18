package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"kalyx/internal/cloudflare"
	"kalyx/internal/storage"
)

func (s *Server) cfGetCache(w http.ResponseWriter, r *http.Request, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var list cloudflare.CacheList
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		list, err = s.cfClient().ListCacheRules(r.Context(), token, zone.CFZoneID)
		return cfCacheCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfCacheListView(list))
}

func (s *Server) cfCreateCacheRule(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, in, ok := s.cfReadCacheRule(w, r, rawID)
	if !ok {
		return
	}
	var rule cloudflare.CacheRule
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		rule, err = s.cfClient().CreateCacheRule(r.Context(), token, zone.CFZoneID, in)
		return cfCacheCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_CACHE_RULE_CREATE", "cf_zone", rawID, cfCacheAudit(rule))
	writeJSON(w, http.StatusOK, cfCacheView(rule))
}

func (s *Server) cfUpdateCacheRule(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRuleID string) {
	zoneID, in, ok := s.cfReadCacheRule(w, r, rawZoneID)
	if !ok {
		return
	}
	if !cfCacheRuleIDOK(rawRuleID) {
		writeCFCallErr(w, errCFCacheRule)
		return
	}
	var rule cloudflare.CacheRule
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, token, err := s.cfZoneAndToken(r, zoneID)
		if err != nil {
			return err
		}
		rule, err = s.cfClient().UpdateCacheRule(r.Context(), token, zone.CFZoneID, rawRuleID, in)
		return cfCacheCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_CACHE_RULE_UPDATE", "cf_zone", rawZoneID, cfCacheAudit(rule))
	writeJSON(w, http.StatusOK, cfCacheView(rule))
}

func (s *Server) cfDeleteCacheRule(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRuleID string) {
	zoneID, err := parseCFID(rawZoneID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if !cfCacheRuleIDOK(rawRuleID) {
		writeCFCallErr(w, errCFCacheRule)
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
		err = s.cfClient().DeleteCacheRule(r.Context(), token, zone.CFZoneID, rawRuleID)
		return cfCacheCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_CACHE_RULE_DELETE", "cf_zone", rawZoneID, map[string]any{
		"rule_id":        rawRuleID,
		"dns_pool_write": false,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cfPurgeCache(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Everything bool     `json:"everything"`
		Files      []string `json:"files"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	in, err := normalizeCFPurge(req.Everything, req.Files)
	if err != nil {
		writeCFCallErr(w, err)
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
		err = s.cfClient().PurgeCache(r.Context(), token, zone.CFZoneID, in)
		return cfCacheCallErr(token, err)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_CACHE_PURGE", "cf_zone", rawID, map[string]any{
		"everything":     in.Everything,
		"files":          in.Files,
		"dns_pool_write": false,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cfReadCacheRule(w http.ResponseWriter, r *http.Request, rawID string) (int64, cloudflare.CacheRuleInput, bool) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, cloudflare.CacheRuleInput{}, false
	}
	var req struct {
		Description string `json:"description"`
		Enabled     *bool  `json:"enabled"`
		Match       string `json:"match"`
		Host        string `json:"host"`
		Path        string `json:"path"`
		Extensions  string `json:"extensions"`
		Expression  string `json:"expression"`
		Cache       *bool  `json:"cache"`
		EdgeTTL     *int   `json:"edge_ttl"`
		BrowserMode string `json:"browser_mode"`
		BrowserTTL  *int   `json:"browser_ttl"`
	}
	if !decodeCFJSON(w, r, &req) {
		return 0, cloudflare.CacheRuleInput{}, false
	}
	in, err := normalizeCFCacheRule(req.Description, req.Enabled, req.Match, req.Host, req.Path, req.Extensions, req.Expression, req.Cache, req.EdgeTTL, req.BrowserMode, req.BrowserTTL)
	if err != nil {
		writeCFCallErr(w, err)
		return 0, cloudflare.CacheRuleInput{}, false
	}
	if !s.cfModuleOn(w, r) {
		return 0, cloudflare.CacheRuleInput{}, false
	}
	return zoneID, in, true
}

func (s *Server) cfZoneAndToken(r *http.Request, zoneID int64) (storage.CFZone, string, error) {
	zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
	if err != nil {
		return storage.CFZone{}, "", err
	}
	token, err := s.cfZoneToken(r.Context(), zone)
	if err != nil {
		return storage.CFZone{}, "", err
	}
	return zone, token, nil
}

func cfCacheCallErr(token string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, cloudflare.ErrCacheRuleNotFound) {
		return errCFCacheMissing
	}
	if errors.Is(err, cloudflare.ErrCacheRuleLocked) {
		return errCFCacheLocked
	}
	msg := cloudflare.RedactToken(err.Error(), token)
	return &cloudflare.APIError{Message: msg}
}

func normalizeCFCacheRule(description string, enabled *bool, match, host, path, extensions, expression string, cache *bool, edgeTTL *int, browserMode string, browserTTL *int) (cloudflare.CacheRuleInput, error) {
	if cache == nil {
		return cloudflare.CacheRuleInput{}, errCFCacheRule
	}
	expr, err := cfCacheExpression(match, host, path, extensions, expression)
	if err != nil {
		return cloudflare.CacheRuleInput{}, err
	}
	in := cloudflare.CacheRuleInput{
		Description: strings.TrimSpace(description),
		Expression:  expr,
		Enabled:     enabled == nil || *enabled,
		Cache:       *cache,
	}
	if len(in.Description) > 512 {
		return cloudflare.CacheRuleInput{}, errCFCacheRule
	}
	if edgeTTL != nil {
		if *edgeTTL < 0 || *edgeTTL > 31536000 {
			return cloudflare.CacheRuleInput{}, errCFCacheRule
		}
		in.EdgeTTL = *edgeTTL
	}
	switch strings.TrimSpace(browserMode) {
	case "", "respect_origin":
	case "bypass":
		in.BrowserMode = "bypass"
	case "override":
		in.BrowserMode = "override"
		if browserTTL == nil || *browserTTL < 0 || *browserTTL > 31536000 {
			return cloudflare.CacheRuleInput{}, errCFCacheRule
		}
		in.BrowserTTL = *browserTTL
	default:
		return cloudflare.CacheRuleInput{}, errCFCacheRule
	}
	return in, nil
}

func cfCacheExpression(match, host, path, extensions, expression string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(match)) {
	case "all":
		return "true", nil
	case "host":
		host = strings.ToLower(strings.TrimSpace(host))
		if !cfCacheHostOK(host) {
			return "", errCFCacheRule
		}
		return `(http.host eq "` + host + `")`, nil
	case "path":
		path = strings.TrimSpace(path)
		if len(path) < 2 || len(path) > 512 || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "\"\\\r\n") {
			return "", errCFCacheRule
		}
		return `(starts_with(http.request.uri.path, "` + path + `"))`, nil
	case "extension":
		parts := strings.FieldsFunc(strings.ToLower(extensions), func(r rune) bool {
			return r == ',' || r == ' ' || r == '\n' || r == '\r' || r == '\t'
		})
		if len(parts) == 0 || len(parts) > 20 {
			return "", errCFCacheRule
		}
		quoted := make([]string, 0, len(parts))
		seen := map[string]bool{}
		for _, part := range parts {
			part = strings.TrimPrefix(part, ".")
			if part == "" || seen[part] || len(part) > 10 || strings.Trim(part, "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
				return "", errCFCacheRule
			}
			seen[part] = true
			quoted = append(quoted, `"`+part+`"`)
		}
		return `(http.request.uri.path.extension in {` + strings.Join(quoted, " ") + `})`, nil
	case "custom":
		expression = strings.TrimSpace(expression)
		if expression == "" || len(expression) > 4096 {
			return "", errCFCacheRule
		}
		return expression, nil
	default:
		return "", errCFCacheRule
	}
}

func cfCacheHostOK(host string) bool {
	if len(host) < 1 || len(host) > 253 || !strings.Contains(host, ".") || strings.Contains(host, "..") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		if strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	return true
}

func normalizeCFPurge(everything bool, files []string) (cloudflare.PurgeInput, error) {
	if everything {
		if len(files) > 0 {
			return cloudflare.PurgeInput{}, errCFPurge
		}
		return cloudflare.PurgeInput{Everything: true}, nil
	}
	if len(files) == 0 || len(files) > 100 {
		return cloudflare.PurgeInput{}, errCFPurge
	}
	out := make([]string, 0, len(files))
	seen := map[string]bool{}
	for _, raw := range files {
		item := strings.TrimSpace(raw)
		if item == "" || seen[item] {
			continue
		}
		if len(item) > 2048 || strings.ContainsAny(item, " \r\n") {
			return cloudflare.PurgeInput{}, errCFPurge
		}
		parsed, err := url.Parse(item)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
			return cloudflare.PurgeInput{}, errCFPurge
		}
		seen[item] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return cloudflare.PurgeInput{}, errCFPurge
	}
	return cloudflare.PurgeInput{Files: out}, nil
}

func cfCacheRuleIDOK(raw string) bool {
	if len(raw) < 1 || len(raw) > 64 {
		return false
	}
	return strings.Trim(raw, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

func cfCacheListView(list cloudflare.CacheList) map[string]any {
	rules := make([]map[string]any, 0, len(list.Rules))
	for _, item := range list.Rules {
		rules = append(rules, cfCacheView(item))
	}
	return map[string]any{"rules": rules}
}

func cfCacheView(rule cloudflare.CacheRule) map[string]any {
	mode := rule.BrowserMode
	if mode == "" {
		mode = "respect_origin"
	}
	return map[string]any{
		"id":           rule.ID,
		"description":  rule.Description,
		"expression":   rule.Expression,
		"enabled":      rule.Enabled,
		"cache":        rule.Cache,
		"edge_ttl":     rule.EdgeTTL,
		"browser_mode": mode,
		"browser_ttl":  rule.BrowserTTL,
		"editable":     rule.Editable,
	}
}

func cfCacheAudit(rule cloudflare.CacheRule) map[string]any {
	cacheValue := false
	if rule.Cache != nil {
		cacheValue = *rule.Cache
	}
	return map[string]any{
		"description":    rule.Description,
		"expression":     rule.Expression,
		"enabled":        rule.Enabled,
		"cache":          cacheValue,
		"edge_ttl":       rule.EdgeTTL,
		"browser_mode":   rule.BrowserMode,
		"browser_ttl":    rule.BrowserTTL,
		"dns_pool_write": false,
	}
}
