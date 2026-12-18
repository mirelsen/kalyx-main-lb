package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"kalyx/internal/cloudflare"
	"kalyx/internal/storage"
)

type cfRecordLink struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

type cfInventory struct {
	MainHosts map[string]bool
	MainIPs   map[string]bool
	LBHosts   map[string]string
	LBIPs     map[string]string
	DNSHosts  map[string]bool
}

type cfRecordView struct {
	storage.CFRecord
	Links []cfRecordLink `json:"links"`
}

func (s *Server) cfGetZone(w http.ResponseWriter, r *http.Request, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	zone, err := s.cfStore().GetCFZone(r.Context(), id)
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	records, err := s.cfStore().ListCFRecords(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	warnings, err := s.cfStore().ListCFWarnings(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	inv := s.cfInventory(r.Context())
	views := make([]cfRecordView, 0, len(records))
	for _, item := range records {
		views = append(views, cfRecordView{CFRecord: item, Links: cfRecordLinks(item.Name, item.Content, inv)})
	}
	if warnings == nil {
		warnings = []storage.CFWarning{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"zone":     zone,
		"records":  views,
		"warnings": warnings,
	})
}

func (s *Server) cfCreateRecord(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		TTL      int    `json:"ttl"`
		Proxied  *bool  `json:"proxied"`
		Priority *int   `json:"priority"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	settings, err := s.cfStore().GetCFSettings(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	if !settings.Enabled {
		writeCFCallErr(w, errCFDisabled)
		return
	}
	var created storage.CFRecord
	err = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			return err
		}
		if !current.Enabled {
			return errCFDisabled
		}
		zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
		if err != nil {
			return err
		}
		input, err := normalizeCFRecordInput(req.Type, req.Name, req.Content, req.TTL, req.Proxied, req.Priority, zone.Name)
		if err != nil {
			return err
		}
		acc, err := s.cfStore().GetCFAccountSecret(r.Context(), zone.AccountID)
		if err != nil {
			return err
		}
		token, err := s.decryptCFToken(acc.TokenEnc)
		if err != nil {
			return err
		}
		remote, err := s.cfClient().CreateDNSRecord(r.Context(), token, zone.CFZoneID, input)
		if err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		token = ""
		if strings.TrimSpace(remote.ID) == "" {
			return &cloudflare.APIError{Message: "cloudflare did not return a dns record"}
		}
		synced := time.Now().UTC()
		created = storage.CFRecord{
			ZoneID:       zone.ID,
			CFRecordID:   remote.ID,
			Type:         remote.Type,
			Name:         remote.Name,
			Content:      remote.Content,
			TTL:          remote.TTL,
			Proxied:      remote.Proxied,
			Priority:     remote.Priority,
			Status:       "present",
			LastSyncedAt: &synced,
		}
		if created.Type == "" {
			created.Type = input.Type
		}
		if created.Name == "" {
			created.Name = input.Name
		}
		return s.cfStore().UpsertCFRecord(r.Context(), created)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_RECORD_CREATE", "cf_record", created.CFRecordID, map[string]any{
		"zone_id": zoneID,
		"type":    created.Type,
		"name":    created.Name,
		"ttl":     created.TTL,
		"proxied": created.Proxied,
	})
	inv := s.cfInventory(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{
		"record": cfRecordView{CFRecord: created, Links: cfRecordLinks(created.Name, created.Content, inv)},
	})
}

func (s *Server) cfSyncZoneRecords(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	zoneID, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	settings, err := s.cfStore().GetCFSettings(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	if !settings.Enabled {
		writeCFCallErr(w, errCFDisabled)
		return
	}
	var count int
	err = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(r.Context())
		if err != nil {
			return err
		}
		if !current.Enabled {
			return errCFDisabled
		}
		zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
		if err != nil {
			return err
		}
		acc, err := s.cfStore().GetCFAccountSecret(r.Context(), zone.AccountID)
		if err != nil {
			return err
		}
		token, err := s.decryptCFToken(acc.TokenEnc)
		if err != nil {
			return err
		}
		count, err = s.importCFZoneRecords(r.Context(), token, zone)
		token = ""
		return err
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_RECORD_SYNC", "cf_zone", rawID, map[string]any{"records": count})
	writeJSON(w, http.StatusOK, map[string]any{"records": count})
}

func (s *Server) cfDismissWarning(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := s.cfStore().DismissCFWarning(r.Context(), id); err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_WARNING_DISMISS", "cf_warning", rawID, map[string]any{"cloudflare_write": false})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) importCFZoneRecords(ctx context.Context, token string, zone storage.CFZone) (int, error) {
	remote, err := s.cfClient().ListDNSRecords(ctx, token, zone.CFZoneID)
	if err != nil {
		return 0, &cloudflare.APIError{Message: cloudflare.RedactToken(err.Error(), token)}
	}
	local, err := s.cfStore().ListCFRecords(ctx, zone.ID)
	if err != nil {
		return 0, err
	}
	open, err := s.cfStore().ListCFWarnings(ctx, zone.ID)
	if err != nil {
		return 0, err
	}
	byID := map[string]storage.CFRecord{}
	for _, item := range local {
		byID[item.CFRecordID] = item
	}
	inv := s.cfInventory(ctx)
	seen := make([]string, 0, len(remote))
	synced := time.Now().UTC()
	for _, item := range remote {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		next := storage.CFRecord{
			ZoneID:       zone.ID,
			CFRecordID:   item.ID,
			Type:         item.Type,
			Name:         item.Name,
			Content:      item.Content,
			TTL:          item.TTL,
			Proxied:      item.Proxied,
			Priority:     item.Priority,
			Status:       "present",
			LastSyncedAt: &synced,
		}
		if prev, ok := byID[item.ID]; ok && cfRecordSnap(prev) != cfRecordSnap(next) {
			s.noteCFRecordDrift(ctx, open, zone.ID, prev, next, "changed", inv)
		}
		if err := s.cfStore().UpsertCFRecord(ctx, next); err != nil {
			return len(seen), err
		}
		seen = append(seen, item.ID)
	}
	for _, prev := range local {
		if prev.Status == "missing_remote" {
			continue
		}
		found := false
		for _, id := range seen {
			if id == prev.CFRecordID {
				found = true
				break
			}
		}
		if found {
			continue
		}
		blank := storage.CFRecord{ZoneID: zone.ID, CFRecordID: prev.CFRecordID, Name: prev.Name}
		s.noteCFRecordDrift(ctx, open, zone.ID, prev, blank, "deleted", inv)
	}
	if err := s.cfStore().MarkCFRecordsMissing(ctx, zone.ID, seen); err != nil {
		return len(seen), err
	}
	return len(seen), nil
}

func (s *Server) noteCFRecordDrift(ctx context.Context, open []storage.CFWarning, zoneID int64, before, after storage.CFRecord, kind string, inv cfInventory) {
	name := before.Name
	if kind == "changed" && after.Name != "" {
		name = after.Name
	}
	links := cfRecordLinks(before.Name, before.Content, inv)
	for _, extra := range cfRecordLinks(after.Name, after.Content, inv) {
		if !cfLinkExists(links, extra) {
			links = append(links, extra)
		}
	}
	afterRaw := []byte("{}")
	if kind != "deleted" {
		afterRaw = []byte(cfRecordSnap(after))
	}
	beforeRaw := []byte(cfRecordSnap(before))
	linkRaw, _ := json.Marshal(links)
	if cfWarningOpen(open, before.CFRecordID, kind, afterRaw) {
		return
	}
	_ = s.cfStore().InsertCFWarning(ctx, storage.CFWarning{
		ZoneID:     zoneID,
		CFRecordID: before.CFRecordID,
		Name:       name,
		Kind:       kind,
		Before:     beforeRaw,
		After:      json.RawMessage(afterRaw),
		Links:      linkRaw,
	})
}

func (s *Server) cfInventory(ctx context.Context) cfInventory {
	inv := cfInventory{
		MainHosts: map[string]bool{},
		MainIPs:   map[string]bool{},
		LBHosts:   map[string]string{},
		LBIPs:     map[string]string{},
		DNSHosts:  map[string]bool{},
	}
	addHost := func(dst map[string]bool, value string) {
		value = cfNormalizeHost(value)
		if value != "" {
			dst[value] = true
		}
	}
	addHost(inv.MainHosts, s.cfg.PublicDomain)
	snap := s.readMainSettingsSnapshot()
	addHost(inv.MainHosts, snap.PublicDomain)
	addHost(inv.MainHosts, snap.MainUIDNS)
	if secret, err := s.cfStore().GetRuntimeSecret(ctx, "main_ui_dns"); err == nil {
		addHost(inv.MainHosts, secret)
	}
	if nodes, err := s.cfStore().ListLBNodes(ctx); err == nil {
		for _, node := range nodes {
			name := strings.TrimSpace(node.Name)
			if name == "" {
				name = "LB"
			}
			if ip := cfNormalizeIP(node.PublicIP); ip != "" {
				inv.LBIPs[ip] = name
			}
		}
	}
	if entries, err := s.cfStore().ListDNSEntries(ctx); err == nil {
		names := map[int64]string{}
		if nodes, err := s.cfStore().ListLBNodes(ctx); err == nil {
			for _, node := range nodes {
				names[node.ID] = strings.TrimSpace(node.Name)
			}
		}
		for _, entry := range entries {
			host := cfNormalizeHost(entry.Hostname)
			if host == "" {
				continue
			}
			inv.DNSHosts[host] = true
			if entry.LBNodeID != nil {
				label := names[*entry.LBNodeID]
				if label == "" {
					label = entry.LBNodeName
				}
				if label == "" {
					label = "LB"
				}
				inv.LBHosts[host] = label
			}
		}
	}
	if ips, err := s.cfStore().ListIPPoolEntries(ctx); err == nil {
		names := map[int64]string{}
		if nodes, err := s.cfStore().ListLBNodes(ctx); err == nil {
			for _, node := range nodes {
				names[node.ID] = strings.TrimSpace(node.Name)
			}
		}
		for _, entry := range ips {
			ip := cfNormalizeIP(entry.IP)
			if ip == "" {
				continue
			}
			if entry.LBNodeID == nil {
				inv.MainIPs[ip] = true
				continue
			}
			label := names[*entry.LBNodeID]
			if label == "" {
				label = "LB"
			}
			inv.LBIPs[ip] = label
		}
	}
	return inv
}

func cfRecordLinks(name, content string, inv cfInventory) []cfRecordLink {
	host := cfNormalizeHost(name)
	valueHost := cfNormalizeHost(content)
	ip := cfNormalizeIP(content)
	out := []cfRecordLink{}
	if host != "" && inv.MainHosts[host] {
		out = append(out, cfRecordLink{Kind: "main", Label: "MAIN"})
	}
	if host != "" && inv.DNSHosts[host] {
		out = append(out, cfRecordLink{Kind: "dns_pool", Label: "DNS Pool"})
	}
	if host != "" && inv.LBHosts[host] != "" {
		out = append(out, cfRecordLink{Kind: "lb", Label: inv.LBHosts[host]})
	}
	if ip != "" && inv.MainIPs[ip] {
		out = append(out, cfRecordLink{Kind: "main", Label: "MAIN"})
	}
	if ip != "" && inv.LBIPs[ip] != "" {
		out = append(out, cfRecordLink{Kind: "lb", Label: inv.LBIPs[ip]})
	}
	if valueHost != "" && valueHost != host && inv.MainHosts[valueHost] {
		out = append(out, cfRecordLink{Kind: "main", Label: "MAIN"})
	}
	if valueHost != "" && valueHost != host && inv.DNSHosts[valueHost] {
		out = append(out, cfRecordLink{Kind: "dns_pool", Label: "DNS Pool"})
	}
	return dedupeCFLinks(out)
}

func cfRecordSnap(item storage.CFRecord) string {
	raw, _ := json.Marshal(struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Content  string `json:"content"`
		TTL      int    `json:"ttl"`
		Proxied  *bool  `json:"proxied,omitempty"`
		Priority *int   `json:"priority,omitempty"`
	}{item.Type, item.Name, item.Content, item.TTL, item.Proxied, item.Priority})
	return string(raw)
}

func cfWarningOpen(open []storage.CFWarning, recordID, kind string, after []byte) bool {
	want := strings.TrimSpace(string(after))
	if want == "" {
		want = "{}"
	}
	for _, item := range open {
		if item.CFRecordID == recordID && item.Kind == kind && sameCFJSON(item.After, []byte(want)) {
			return true
		}
	}
	return false
}

func sameCFJSON(left, right []byte) bool {
	var a, b any
	if json.Unmarshal(left, &a) != nil || json.Unmarshal(right, &b) != nil {
		return strings.TrimSpace(string(left)) == strings.TrimSpace(string(right))
	}
	la, errA := json.Marshal(a)
	lb, errB := json.Marshal(b)
	if errA != nil || errB != nil {
		return false
	}
	return string(la) == string(lb)
}

func cfLinkExists(list []cfRecordLink, item cfRecordLink) bool {
	for _, current := range list {
		if current.Kind == item.Kind && current.Label == item.Label {
			return true
		}
	}
	return false
}

func dedupeCFLinks(list []cfRecordLink) []cfRecordLink {
	out := make([]cfRecordLink, 0, len(list))
	for _, item := range list {
		if !cfLinkExists(out, item) {
			out = append(out, item)
		}
	}
	return out
}

func cfNormalizeHost(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	return strings.TrimSuffix(value, ".")
}

func cfNormalizeIP(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if strings.Contains(value, "://") || strings.Contains(value, "/") {
		return ""
	}
	if strings.Count(value, ".") == 3 || strings.Contains(value, ":") {
		return value
	}
	return ""
}

func normalizeCFRecordInput(recordType, name, content string, ttl int, proxied *bool, priority *int, zoneName string) (cloudflare.DNSRecordInput, error) {
	recordType = strings.ToUpper(strings.TrimSpace(recordType))
	switch recordType {
	case "A", "AAAA", "CNAME", "MX", "TXT", "NS":
	default:
		return cloudflare.DNSRecordInput{}, errCFInvalidRecord
	}
	name = qualifyCFRecordName(name, zoneName)
	if name == "" {
		return cloudflare.DNSRecordInput{}, errCFInvalidRecord
	}
	content = strings.TrimSpace(content)
	if content == "" || len(content) > 2048 {
		return cloudflare.DNSRecordInput{}, errCFInvalidRecord
	}
	if ttl != 1 && (ttl < 60 || ttl > 86400) {
		return cloudflare.DNSRecordInput{}, errCFInvalidRecord
	}
	input := cloudflare.DNSRecordInput{Type: recordType, Name: name, Content: content, TTL: ttl}
	if recordType == "A" || recordType == "AAAA" || recordType == "CNAME" {
		value := false
		if proxied != nil {
			value = *proxied
		}
		input.Proxied = &value
	}
	if recordType == "MX" {
		value := 10
		if priority != nil {
			value = *priority
		}
		if value < 0 || value > 65535 {
			return cloudflare.DNSRecordInput{}, errCFInvalidRecord
		}
		input.Priority = &value
	}
	return input, nil
}

func qualifyCFRecordName(name, zoneName string) string {
	name = cfNormalizeHost(name)
	zoneName = cfNormalizeHost(zoneName)
	if name == "" || zoneName == "" {
		return ""
	}
	if name == "@" || name == zoneName {
		return zoneName
	}
	if strings.HasSuffix(name, "."+zoneName) {
		return name
	}
	if strings.Contains(name, ".") {
		return ""
	}
	return name + "." + zoneName
}
