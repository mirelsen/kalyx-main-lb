package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const gatewayDatacenterASNSecret = "gateway_datacenter_asn"

type datacenterASNItem struct {
	ASN       int64  `json:"asn"`
	Org       string `json:"org"`
	Blocked   bool   `json:"blocked"`
	Protected bool   `json:"protected,omitempty"`
	Hits      int    `json:"hits,omitempty"`
	IPs       int    `json:"ips,omitempty"`
}

type datacenterASNSettings struct {
	Enabled             bool                     `json:"enabled"`
	FirewallEnabled     bool                     `json:"firewall_enabled"`
	FirewallStale       bool                     `json:"firewall_stale,omitempty"`
	FirewallAppliedAt   string                   `json:"firewall_applied_at,omitempty"`
	FirewallPrefixCount int                      `json:"firewall_prefix_count,omitempty"`
	FirewallAllowCount  int                      `json:"firewall_allow_count,omitempty"`
	FirewallSkippedASNs []int64                  `json:"firewall_skipped_asns,omitempty"`
	FirewallNodes       []datacenterFirewallNode `json:"firewall_nodes,omitempty"`
	ScannedAt           string                   `json:"scanned_at,omitempty"`
	Source              string                   `json:"source,omitempty"`
	Items               []datacenterASNItem      `json:"items"`
}

func (s *Server) loadDatacenterASNSettings(ctx context.Context) datacenterASNSettings {
	out := datacenterASNSettings{Items: []datacenterASNItem{}}
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := s.repo.GetRuntimeSecret(ctx, gatewayDatacenterASNSecret)
	if err != nil {
		return out
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return datacenterASNSettings{Items: []datacenterASNItem{}}
	}
	if out.Items == nil {
		out.Items = []datacenterASNItem{}
	}
	return out
}

func (s *Server) saveDatacenterASNSettings(ctx context.Context, cfg datacenterASNSettings) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.Items == nil {
		cfg.Items = []datacenterASNItem{}
	}
	sort.SliceStable(cfg.Items, func(i, j int) bool {
		oi := strings.ToLower(strings.TrimSpace(cfg.Items[i].Org))
		oj := strings.ToLower(strings.TrimSpace(cfg.Items[j].Org))
		if oi == oj {
			return cfg.Items[i].ASN < cfg.Items[j].ASN
		}
		return oi < oj
	})
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return s.repo.UpsertRuntimeSecret(ctx, gatewayDatacenterASNSecret, string(raw))
}

func (s *Server) datacenterASNDenySet(ctx context.Context) map[string]struct{} {
	cfg := s.loadDatacenterASNSettings(ctx)
	if !cfg.Enabled {
		return nil
	}
	out := make(map[string]struct{}, len(cfg.Items))
	for _, item := range cfg.Items {
		if !item.Blocked || item.ASN <= 0 {
			continue
		}
		out[strconv.FormatInt(item.ASN, 10)] = struct{}{}
	}
	return out
}

func datacenterASNMMDBPaths() []string {
	return []string{
		"/app/data/geoip/GeoLite2-ASN.mmdb",
		"/app/data/geoip/GeoIP2-ISP.mmdb",
		"/data/geoip/GeoLite2-ASN.mmdb",
		"/root/kalyx/data/geoip/GeoLite2-ASN.mmdb",
	}
}

func findDatacenterASNMMDB() string {
	for _, path := range datacenterASNMMDBPaths() {
		if st, err := os.Stat(path); err == nil && !st.IsDir() && st.Size() > 0 {
			return path
		}
	}
	return ""
}

func isResidentialASNOrg(org string) bool {
	o := strings.ToLower(strings.TrimSpace(org))
	if o == "" {
		return false
	}
	for _, needle := range []string{
		"broadband", "cable tv", "cable communications", "mobile", "wireless",
		"fios", "dsl", "gpon", "ftth", "fiber to the home",
		"rcs & rds", "rcs-rds", "digi spain", "digi romania",
		"vodafone", "orange romania", "telekom romania",
		"comcast", "verizon fios", "charter communications",
	} {
		if strings.Contains(o, needle) {
			return true
		}
	}
	return false
}

func isDatacenterASNOrg(org string) bool {
	o := strings.ToLower(strings.TrimSpace(org))
	if o == "" || isResidentialASNOrg(o) {
		return false
	}
	for _, needle := range []string{
		"datacenter", "data center", "data-center", "data centre",
		"colocation", "co-location", " colo ", "colo,",
		"hosting", "hoster", "vps", "dedicated server", "server farm",
		"cloud computing", "cloud services", "cloud platform",
		"cdn", "anycast", "vpn", "proxy",
		"amazon", "aws", "google llc", "google cloud", "microsoft", "azure",
		"digitalocean", "hetzner", "ovh", "linode", "akamai", "cloudflare",
		"fastly", "contabo", "vultr", "oracle", "alibaba", "aliyun",
		"tencent", "huawei cloud", "leaseweb", "choopa", "psychz", "m247",
		"datacamp", "scaleway", "online s.a.s", "ionos", "rackspace",
		"softlayer", "constant", "dreamhost", "upcloud", "kamatera",
		"hivelocity", "phoenixnap", "quadranet", "serverius", "time4vps",
		"hostinger", "ovhcloud", "amazon.com", "amazon-02", "amazon-aes",
	} {
		if strings.Contains(o, needle) {
			return true
		}
	}
	if strings.Contains(o, "cloud") && (strings.Contains(o, "host") || strings.Contains(o, "server") || strings.Contains(o, "network") || strings.Contains(o, "llc") || strings.Contains(o, "inc")) {
		return true
	}
	return false
}

func mergeInspectorDatacenterASNs(existing []datacenterASNItem, scanned []datacenterASNItem) []datacenterASNItem {
	prev := map[int64]datacenterASNItem{}
	for _, item := range existing {
		if item.ASN > 0 {
			prev[item.ASN] = item
		}
	}
	out := make([]datacenterASNItem, 0, len(scanned)+len(existing))
	seen := map[int64]struct{}{}
	for _, item := range scanned {
		if old, ok := prev[item.ASN]; ok {
			item.Blocked = old.Blocked
			if strings.TrimSpace(old.Org) != "" && strings.TrimSpace(item.Org) == "" {
				item.Org = old.Org
			}
		} else {
			item.Blocked = true
		}
		out = append(out, item)
		seen[item.ASN] = struct{}{}
	}
	for _, old := range existing {
		if old.ASN <= 0 {
			continue
		}
		if _, ok := seen[old.ASN]; ok {
			continue
		}
		if old.Blocked {
			continue
		}
		old.Hits = 0
		old.IPs = 0
		out = append(out, old)
		seen[old.ASN] = struct{}{}
	}
	return out
}

func datacenterASNCounts(items []datacenterASNItem) (blocked, unblocked int) {
	for _, item := range items {
		if item.Blocked {
			blocked++
		} else {
			unblocked++
		}
	}
	return blocked, unblocked
}

func (s *Server) writeDatacenterASNResponse(w http.ResponseWriter, cfg datacenterASNSettings) {
	blocked, unblocked := datacenterASNCounts(cfg.Items)
	protect := s.collectDatacenterFirewallProtect(context.Background())
	items := annotateDatacenterASNItems(cfg.Items, protect.SkipASNs)
	skipped := cfg.FirewallSkippedASNs
	if len(skipped) == 0 && len(protect.SkipASNs) > 0 {
		skipped = make([]int64, 0, len(protect.SkipASNs))
		for asn := range protect.SkipASNs {
			skipped = append(skipped, asn)
		}
		sort.Slice(skipped, func(i, j int) bool { return skipped[i] < skipped[j] })
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":               cfg.Enabled,
		"firewall_enabled":      cfg.FirewallEnabled,
		"firewall_stale":        cfg.FirewallStale,
		"firewall_applied_at":   cfg.FirewallAppliedAt,
		"firewall_prefix_count": cfg.FirewallPrefixCount,
		"firewall_allow_count":  cfg.FirewallAllowCount,
		"firewall_skipped_asns": skipped,
		"firewall_nodes":        cfg.FirewallNodes,
		"scanned_at":            cfg.ScannedAt,
		"source":                cfg.Source,
		"blocked_count":         blocked,
		"unblocked_count":       unblocked,
		"items":                 items,
	})
}

func (s *Server) handleAdminSecurityGatewayDatacenterASN(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.writeDatacenterASNResponse(w, s.loadDatacenterASNSettings(r.Context()))
}

func (s *Server) scanDatacenterASNsFromInspector(ctx context.Context) ([]datacenterASNItem, []string) {
	rows, warnings := s.collectGatewayInspectorRows(ctx, gatewayInspectorQuery{
		Scope:          "both",
		OnlySuspicious: true,
		HideKnownIPs:   true,
		Limit:          3000,
		SSHTimeout:     20 * time.Second,
	})
	protect := s.collectDatacenterFirewallProtect(ctx)
	type agg struct {
		org  string
		hits int
		ips  map[string]struct{}
	}
	byASN := map[int64]*agg{}
	for _, row := range rows {
		asn := row.ASN
		if asn <= 0 {
			continue
		}
		if _, skip := protect.SkipASNs[asn]; skip {
			continue
		}
		org := strings.TrimSpace(row.ISP)
		if isResidentialASNOrg(org) || !isDatacenterASNOrg(org) {
			continue
		}
		cur, ok := byASN[asn]
		if !ok {
			cur = &agg{org: org, ips: map[string]struct{}{}}
			byASN[asn] = cur
		}
		if cur.org == "" && org != "" {
			cur.org = org
		}
		cur.hits++
		if ip := normalizeKnownIP(row.IP); ip != "" {
			cur.ips[ip] = struct{}{}
		}
	}
	out := make([]datacenterASNItem, 0, len(byASN))
	for asn, cur := range byASN {
		out = append(out, datacenterASNItem{
			ASN:     asn,
			Org:     cur.org,
			Blocked: true,
			Hits:    cur.hits,
			IPs:     len(cur.ips),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Hits != out[j].Hits {
			return out[i].Hits > out[j].Hits
		}
		return out[i].ASN < out[j].ASN
	})
	return out, warnings
}

func (s *Server) handleAdminSecurityGatewayDatacenterASNScan(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	scanned, warnings := s.scanDatacenterASNsFromInspector(r.Context())
	current := s.loadDatacenterASNSettings(r.Context())
	current.Enabled = true
	current.ScannedAt = time.Now().UTC().Format(time.RFC3339)
	current.Source = "inspector"
	current.Items = mergeInspectorDatacenterASNs(current.Items, scanned)
	if current.FirewallEnabled {
		current.FirewallStale = true
	}
	if err := s.saveDatacenterASNSettings(r.Context(), current); err != nil {
		http.Error(w, "failed to save datacenter ASN list", http.StatusInternalServerError)
		return
	}
	s.invalidateGatewayPolicyCache()
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_DATACENTER_ASN", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"action":   "scan_inspector",
		"count":    len(scanned),
		"source":   "inspector",
		"warnings": warnings,
	})
	s.writeDatacenterASNResponse(w, current)
}

func (s *Server) setDatacenterASNBlocked(w http.ResponseWriter, r *http.Request, blocked bool) {
	user, ok := userFromContext(r.Context())
	if !ok || !isAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ASN int64 `json:"asn"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ASN <= 0 {
		http.Error(w, "asn is required", http.StatusBadRequest)
		return
	}
	current := s.loadDatacenterASNSettings(r.Context())
	found := false
	for i := range current.Items {
		if current.Items[i].ASN == req.ASN {
			current.Items[i].Blocked = blocked
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "asn not found in datacenter list", http.StatusNotFound)
		return
	}
	if current.FirewallEnabled {
		current.FirewallStale = true
	}
	if err := s.saveDatacenterASNSettings(r.Context(), current); err != nil {
		http.Error(w, "failed to save datacenter ASN list", http.StatusInternalServerError)
		return
	}
	s.invalidateGatewayPolicyCache()
	action := "unblock"
	if blocked {
		action = "reblock"
	}
	_ = s.repo.InsertAuditEvent(r.Context(), &user.ID, "UPDATE_GATEWAY_DATACENTER_ASN", "security", "gateway", clientIP(r), r.UserAgent(), map[string]any{
		"action": action,
		"asn":    req.ASN,
	})
	s.writeDatacenterASNResponse(w, current)
}

func (s *Server) handleAdminSecurityGatewayDatacenterASNUnblock(w http.ResponseWriter, r *http.Request) {
	s.setDatacenterASNBlocked(w, r, false)
}

func (s *Server) handleAdminSecurityGatewayDatacenterASNReblock(w http.ResponseWriter, r *http.Request) {
	s.setDatacenterASNBlocked(w, r, true)
}
