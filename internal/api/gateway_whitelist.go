package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

func parseGatewayWhitelistIPs(raw string) (valid []string, invalid []string) {
	raw = strings.NewReplacer(";", ",", "\n", ",", "\r", ",", "\t", ",").Replace(raw)
	seen := map[string]struct{}{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ip := ipv4Only(part)
		if ip == "" {
			invalid = append(invalid, part)
			continue
		}
		if _, ok := seen[ip]; ok {
			continue
		}
		seen[ip] = struct{}{}
		valid = append(valid, ip)
	}
	return valid, invalid
}

func gatewayWhitelistAllows(policy gatewayPolicy, ip string) bool {
	if len(policy.WhitelistIPs) == 0 {
		return false
	}
	v := ipv4Only(ip)
	if v == "" {
		return false
	}
	_, ok := policy.WhitelistIPs[v]
	return ok
}

type gatewayWhitelistItem struct {
	IP        string `json:"ip"`
	ASN       int64  `json:"asn,omitempty"`
	ISP       string `json:"isp,omitempty"`
	Country   string `json:"country,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

func (s *Server) gatewayWhitelistItems(ctx context.Context) ([]gatewayWhitelistItem, error) {
	rows, err := s.repo.ListIPWhitelist(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]gatewayWhitelistItem, 0, len(rows))
	for _, row := range rows {
		ip := ipv4Only(row.Value)
		if ip == "" {
			continue
		}
		item := gatewayWhitelistItem{IP: ip}
		if !row.CreatedAt.IsZero() {
			item.CreatedAt = row.CreatedAt.UTC().Format(time.RFC3339)
		}
		geo := s.lookupGeoIPInfo(ip)
		if geo.ASN > 0 {
			item.ASN = geo.ASN
		}
		item.ISP = strings.TrimSpace(geo.ISP)
		item.Country = strings.TrimSpace(geo.Country)
		out = append(out, item)
	}
	return out, nil
}

func (s *Server) forgetGatewayBan(ctx context.Context, ip string) {
	ip = strings.TrimSpace(ip)
	if ip == "" || s == nil || s.repo == nil {
		return
	}
	if err := s.repo.LiftActiveSecurityBansByIP(ctx, ip); err != nil {
		log.Printf("whitelist lift ban ip=%s err=%v", ip, err)
	}
	if s.gatewayRedis != nil {
		_ = s.gatewayRedis.Del(ctx, gatewayBanRedisKey(ip)).Err()
	}
}

func (s *Server) pushGatewayWhitelistFirewall(ctx context.Context, ips []string, remove bool) {
	if s == nil || len(ips) == 0 {
		return
	}
	cfg := s.loadDatacenterASNSettings(ctx)
	if !cfg.FirewallEnabled {
		return
	}
	var script strings.Builder
	script.WriteString("set +e\n")
	for _, raw := range ips {
		ip := ipv4Only(raw)
		if ip == "" {
			continue
		}
		if remove {
			script.WriteString("ipset del kalyx-dc-allow " + ip + " >/dev/null 2>&1 || true\n")
			continue
		}
		script.WriteString("ipset add kalyx-dc-allow " + ip + " -exist >/dev/null 2>&1 || true\n")
	}
	if _, err := s.runMainHostNetApply(ctx, script.String(), 20*time.Second); err != nil {
		log.Printf("whitelist firewall ipset update failed: %v", err)
	}
	go func(enabled bool) {
		if !enabled {
			return
		}
		bg, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		current := s.loadDatacenterASNSettings(bg)
		if !current.FirewallEnabled {
			return
		}
		if err := s.syncDatacenterFirewall(bg, &current, true); err != nil {
			log.Printf("whitelist firewall sync failed: %v", err)
			return
		}
		if err := s.saveDatacenterASNSettings(bg, current); err != nil {
			log.Printf("whitelist firewall save failed: %v", err)
		}
	}(cfg.FirewallEnabled)
}

func (s *Server) handleAdminSecurityGatewayWhitelist(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodGet:
		items, err := s.gatewayWhitelistItems(r.Context())
		if err != nil {
			http.Error(w, "failed to list whitelist", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case http.MethodPost:
		var req struct {
			IPs   string   `json:"ips"`
			Items []string `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		raw := strings.TrimSpace(req.IPs)
		if len(req.Items) > 0 {
			if raw != "" {
				raw += ","
			}
			raw += strings.Join(req.Items, ",")
		}
		valid, invalid := parseGatewayWhitelistIPs(raw)
		if len(valid) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "no valid ipv4",
				"invalid": invalid,
			})
			return
		}
		added, err := s.repo.AddIPWhitelist(r.Context(), valid)
		if err != nil {
			http.Error(w, "failed to save whitelist", http.StatusInternalServerError)
			return
		}
		for _, ip := range valid {
			s.forgetGatewayBan(r.Context(), ip)
		}
		s.invalidateGatewayPolicyCache()
		datacenterProtectCacheAt = time.Time{}
		s.pushGatewayWhitelistFirewall(r.Context(), valid, false)
		items, err := s.gatewayWhitelistItems(r.Context())
		if err != nil {
			http.Error(w, "failed to list whitelist", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_IP_WHITELIST", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
			"added":   added,
			"invalid": invalid,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"items":   items,
			"added":   added,
			"invalid": invalid,
		})
	case http.MethodDelete:
		ip := ipv4Only(r.URL.Query().Get("ip"))
		if ip == "" {
			http.Error(w, "invalid ip", http.StatusBadRequest)
			return
		}
		if err := s.repo.DeleteIPWhitelist(r.Context(), ip); err != nil {
			http.Error(w, "failed to delete whitelist ip", http.StatusInternalServerError)
			return
		}
		s.invalidateGatewayPolicyCache()
		datacenterProtectCacheAt = time.Time{}
		s.pushGatewayWhitelistFirewall(r.Context(), []string{ip}, true)
		items, err := s.gatewayWhitelistItems(r.Context())
		if err != nil {
			http.Error(w, "failed to list whitelist", http.StatusInternalServerError)
			return
		}
		_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "DELETE_GATEWAY_IP_WHITELIST", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
			"ip": ip,
		})
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
