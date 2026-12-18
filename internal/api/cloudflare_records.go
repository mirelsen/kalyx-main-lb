package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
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
	records = s.cfDropForgottenRecords(r.Context(), records, warnings, inv)
	views := make([]cfRecordView, 0, len(records))
	for _, item := range records {
		views = append(views, cfRecordView{CFRecord: item, Links: cfRecordLinks(item.Name, item.Content, inv)})
	}
	if warnings == nil {
		warnings = []storage.CFWarning{}
	}
	nodes := []map[string]any{}
	if listed, err := s.cfStore().ListLBNodes(r.Context()); err == nil {
		for _, node := range listed {
			nodes = append(nodes, map[string]any{"id": node.ID, "name": node.Name})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"zone":     zone,
		"records":  views,
		"warnings": warnings,
		"nodes":    nodes,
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

func (s *Server) cfUpdateRecord(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRecordID string) {
	zoneID, recordID, ok := parseCFRecordPath(w, rawZoneID, rawRecordID)
	if !ok {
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
	if !s.cfModuleOn(w, r) {
		return
	}
	var updated storage.CFRecord
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		current, zone, err := s.cfOwnedRecord(r.Context(), zoneID, recordID)
		if err != nil {
			return err
		}
		if current.Status == "missing_remote" {
			return errCFRecordMissing
		}
		input, err := normalizeCFRecordInput(req.Type, req.Name, req.Content, req.TTL, req.Proxied, req.Priority, zone.Name)
		if err != nil {
			return err
		}
		token, err := s.cfZoneToken(r.Context(), zone)
		if err != nil {
			return err
		}
		remote, err := s.cfClient().UpdateDNSRecord(r.Context(), token, zone.CFZoneID, current.CFRecordID, input)
		if err != nil {
			msg := cloudflare.RedactToken(err.Error(), token)
			token = ""
			return &cloudflare.APIError{Message: msg}
		}
		token = ""
		updated = cfRecordFromRemote(zone.ID, current.CFRecordID, remote, input)
		return s.cfStore().UpsertCFRecord(r.Context(), updated)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_RECORD_UPDATE", "cf_record", updated.CFRecordID, map[string]any{
		"zone_id": zoneID,
		"type":    updated.Type,
		"name":    updated.Name,
		"ttl":     updated.TTL,
		"proxied": updated.Proxied,
	})
	inv := s.cfInventory(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"record": cfRecordView{CFRecord: updated, Links: cfRecordLinks(updated.Name, updated.Content, inv)},
	})
}

func (s *Server) cfDeleteRecord(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID, rawRecordID string) {
	zoneID, recordID, ok := parseCFRecordPath(w, rawZoneID, rawRecordID)
	if !ok {
		return
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	var removed storage.CFRecord
	err := s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		current, zone, err := s.cfOwnedRecord(r.Context(), zoneID, recordID)
		if err != nil {
			return err
		}
		if current.Status == "missing_remote" {
			return errCFRecordMissing
		}
		token, err := s.cfZoneToken(r.Context(), zone)
		if err != nil {
			return err
		}
		err = s.cfClient().DeleteDNSRecord(r.Context(), token, zone.CFZoneID, current.CFRecordID)
		if err != nil {
			var apiErr *cloudflare.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
				msg := cloudflare.RedactToken(err.Error(), token)
				token = ""
				return &cloudflare.APIError{Message: msg}
			}
		}
		token = ""
		if err := s.cfStore().DeleteCFWarningsForRecord(r.Context(), zone.ID, current.CFRecordID); err != nil {
			return err
		}
		removed = current
		return s.cfStore().DeleteCFRecord(r.Context(), current.ID)
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	s.auditCF(r.Context(), &user, r, "CF_RECORD_DELETE", "cf_record", removed.CFRecordID, map[string]any{
		"zone_id":          zoneID,
		"name":             removed.Name,
		"type":             removed.Type,
		"dns_pool_write":   false,
		"cloudflare_write": true,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

const cfBulkMax = 100

type cfBulkResult struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	OK      bool   `json:"ok"`
	Skipped bool   `json:"skipped"`
	Error   string `json:"error,omitempty"`
	Before  string `json:"before"`
	After   string `json:"after"`
}

func (s *Server) cfBulkRecords(w http.ResponseWriter, r *http.Request, user RequestUser, rawZoneID string) {
	zoneID, err := parseCFID(rawZoneID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	var req struct {
		IDs     []int64 `json:"ids"`
		Action  string  `json:"action"`
		Proxied *bool   `json:"proxied"`
		TTL     *int    `json:"ttl"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	action := strings.TrimSpace(req.Action)
	switch action {
	case "proxy", "ttl", "delete":
	default:
		writeCFCallErr(w, errCFBulkAction)
		return
	}
	ids := uniqueCFIDs(req.IDs)
	if len(ids) == 0 {
		writeCFCallErr(w, errCFBulkEmpty)
		return
	}
	if len(ids) > cfBulkMax {
		writeCFCallErr(w, errCFBulkLimit)
		return
	}
	if action == "proxy" && req.Proxied == nil {
		writeCFCallErr(w, errCFInvalidRecord)
		return
	}
	if action == "ttl" {
		ttl := 0
		if req.TTL != nil {
			ttl = *req.TTL
		}
		if ttl != 1 && (ttl < 60 || ttl > 86400) {
			writeCFCallErr(w, errCFInvalidRecord)
			return
		}
	}
	if !s.cfModuleOn(w, r) {
		return
	}
	batch := strconv.FormatInt(time.Now().UTC().UnixNano(), 36)
	var results []cfBulkResult
	err = s.withCFLock(func() error {
		if err := s.cfRequireEnabled(r.Context()); err != nil {
			return err
		}
		zone, err := s.cfStore().GetCFZone(r.Context(), zoneID)
		if err != nil {
			return err
		}
		token, err := s.cfZoneToken(r.Context(), zone)
		if err != nil {
			return err
		}
		for _, id := range ids {
			results = append(results, s.cfBulkOne(r.Context(), token, zone, id, action, req.Proxied, req.TTL))
		}
		token = ""
		return nil
	})
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if results == nil {
		results = []cfBulkResult{}
	}
	for _, item := range results {
		s.auditCF(r.Context(), &user, r, "CF_RECORD_BULK", "cf_record", strconv.FormatInt(item.ID, 10), map[string]any{
			"batch":            batch,
			"action":           action,
			"name":             item.Name,
			"type":             item.Type,
			"ok":               item.OK,
			"skipped":          item.Skipped,
			"before":           item.Before,
			"after":            item.After,
			"error":            item.Error,
			"dns_pool_write":   false,
			"cloudflare_write": item.OK && !item.Skipped,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"batch": batch, "results": results})
}

func (s *Server) cfBulkOne(ctx context.Context, token string, zone storage.CFZone, recordID int64, action string, proxied *bool, ttl *int) cfBulkResult {
	item, err := s.cfStore().GetCFRecord(ctx, recordID)
	if err != nil || item.ZoneID != zone.ID {
		return cfBulkResult{ID: recordID, Skipped: true, Error: "înregistrarea nu este în această zonă"}
	}
	before := cfBulkDescribe(item)
	result := cfBulkResult{ID: item.ID, Name: item.Name, Type: item.Type, Before: before, After: before}
	if item.Status == "missing_remote" {
		result.Skipped = true
		result.Error = errCFRecordMissing.Error()
		return result
	}
	if action == "proxy" && item.Type != "A" && item.Type != "AAAA" && item.Type != "CNAME" {
		result.Skipped = true
		result.Error = "tipul nu poate fi proxiat"
		return result
	}
	if action == "delete" {
		err = s.cfClient().DeleteDNSRecord(ctx, token, zone.CFZoneID, item.CFRecordID)
		if err != nil {
			var apiErr *cloudflare.APIError
			if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
				result.Error = cloudflare.RedactToken(err.Error(), token)
				return result
			}
		}
		_ = s.cfStore().DeleteCFWarningsForRecord(ctx, zone.ID, item.CFRecordID)
		if err = s.cfStore().DeleteCFRecord(ctx, item.ID); err != nil {
			result.Error = "copia locală nu a putut fi ștearsă"
			return result
		}
		result.OK = true
		result.After = "ștearsă"
		return result
	}
	nextTTL := item.TTL
	nextProxied := item.Proxied
	if action == "ttl" && ttl != nil {
		nextTTL = *ttl
	}
	if action == "proxy" {
		nextProxied = proxied
	}
	input, err := normalizeCFRecordInput(item.Type, item.Name, item.Content, nextTTL, nextProxied, item.Priority, zone.Name)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	remote, err := s.cfClient().UpdateDNSRecord(ctx, token, zone.CFZoneID, item.CFRecordID, input)
	if err != nil {
		result.Error = cloudflare.RedactToken(err.Error(), token)
		return result
	}
	updated := cfRecordFromRemote(zone.ID, item.CFRecordID, remote, input)
	updated.ID = item.ID
	if err := s.cfStore().UpsertCFRecord(ctx, updated); err != nil {
		result.Error = "copia locală nu a putut fi actualizată"
		return result
	}
	result.OK = true
	result.After = cfBulkDescribe(updated)
	return result
}

func cfBulkDescribe(item storage.CFRecord) string {
	proxy := "-"
	if item.Proxied != nil {
		if *item.Proxied {
			proxy = "ON"
		} else {
			proxy = "OFF"
		}
	}
	return item.Content + ", TTL " + strconv.Itoa(item.TTL) + ", proxy " + proxy
}

func uniqueCFIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *Server) cfDismissWarning(w http.ResponseWriter, r *http.Request, user RequestUser, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	warning, err := s.cfStore().GetCFWarning(r.Context(), id)
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if warning.DismissedAt != nil {
		writeCFCallErr(w, storage.ErrCFWarningNotFound)
		return
	}
	removed := false
	if warning.Kind == "deleted" {
		records, err := s.cfStore().ListCFRecords(r.Context(), warning.ZoneID)
		if err != nil {
			writeCFStoreErr(w, err)
			return
		}
		inv := s.cfInventory(r.Context())
		for _, item := range records {
			if item.CFRecordID != warning.CFRecordID || item.Status != "missing_remote" {
				continue
			}
			if cfRecordKeptAfterDismiss(item, warning, inv) {
				break
			}
			if err := s.cfStore().DeleteCFWarningsForRecord(r.Context(), item.ZoneID, item.CFRecordID); err != nil {
				writeCFStoreErr(w, err)
				return
			}
			if err := s.cfStore().DeleteCFRecord(r.Context(), item.ID); err != nil {
				writeCFStoreErr(w, err)
				return
			}
			removed = true
			break
		}
	}
	if !removed {
		if err := s.cfStore().DismissCFWarning(r.Context(), id); err != nil {
			writeCFCallErr(w, err)
			return
		}
	}
	s.auditCF(r.Context(), &user, r, "CF_WARNING_DISMISS", "cf_warning", rawID, map[string]any{
		"cloudflare_write": false,
		"removed_local":    removed,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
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

func parseCFRecordPath(w http.ResponseWriter, rawZoneID, rawRecordID string) (int64, int64, bool) {
	zoneID, err := parseCFID(rawZoneID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, 0, false
	}
	recordID, err := parseCFID(rawRecordID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, 0, false
	}
	return zoneID, recordID, true
}

func (s *Server) cfModuleOn(w http.ResponseWriter, r *http.Request) bool {
	settings, err := s.cfStore().GetCFSettings(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return false
	}
	if !settings.Enabled {
		writeCFCallErr(w, errCFDisabled)
		return false
	}
	return true
}

func (s *Server) cfRequireEnabled(ctx context.Context) error {
	current, err := s.cfStore().GetCFSettings(ctx)
	if err != nil {
		return err
	}
	if !current.Enabled {
		return errCFDisabled
	}
	return nil
}

func (s *Server) cfOwnedRecord(ctx context.Context, zoneID, recordID int64) (storage.CFRecord, storage.CFZone, error) {
	zone, err := s.cfStore().GetCFZone(ctx, zoneID)
	if err != nil {
		return storage.CFRecord{}, storage.CFZone{}, err
	}
	item, err := s.cfStore().GetCFRecord(ctx, recordID)
	if err != nil {
		return storage.CFRecord{}, storage.CFZone{}, err
	}
	if item.ZoneID != zone.ID {
		return storage.CFRecord{}, storage.CFZone{}, storage.ErrCFRecordNotFound
	}
	return item, zone, nil
}

func (s *Server) cfZoneToken(ctx context.Context, zone storage.CFZone) (string, error) {
	acc, err := s.cfStore().GetCFAccountSecret(ctx, zone.AccountID)
	if err != nil {
		return "", err
	}
	return s.decryptCFToken(acc.TokenEnc)
}

func cfRecordFromRemote(zoneID int64, recordID string, remote cloudflare.DNSRecord, input cloudflare.DNSRecordInput) storage.CFRecord {
	synced := time.Now().UTC()
	item := storage.CFRecord{
		ZoneID:       zoneID,
		CFRecordID:   recordID,
		Type:         remote.Type,
		Name:         remote.Name,
		Content:      remote.Content,
		TTL:          remote.TTL,
		Proxied:      remote.Proxied,
		Priority:     remote.Priority,
		Status:       "present",
		LastSyncedAt: &synced,
	}
	if strings.TrimSpace(item.CFRecordID) == "" {
		item.CFRecordID = remote.ID
	}
	if item.Type == "" {
		item.Type = input.Type
	}
	if item.Name == "" {
		item.Name = input.Name
	}
	if item.Content == "" {
		item.Content = input.Content
	}
	if item.TTL == 0 {
		item.TTL = input.TTL
	}
	return item
}

func (s *Server) cfDropForgottenRecords(ctx context.Context, records []storage.CFRecord, warnings []storage.CFWarning, inv cfInventory) []storage.CFRecord {
	openDeleted := map[string]bool{}
	for _, item := range warnings {
		if item.Kind == "deleted" {
			openDeleted[item.CFRecordID] = true
		}
	}
	out := make([]storage.CFRecord, 0, len(records))
	for _, item := range records {
		live := cfRecordLinks(item.Name, item.Content, inv)
		if item.Status == "missing_remote" && len(live) == 0 && !openDeleted[item.CFRecordID] {
			_ = s.cfStore().DeleteCFWarningsForRecord(ctx, item.ZoneID, item.CFRecordID)
			if err := s.cfStore().DeleteCFRecord(ctx, item.ID); err == nil {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

func cfRecordKeptAfterDismiss(item storage.CFRecord, warning storage.CFWarning, inv cfInventory) bool {
	if len(cfRecordLinks(item.Name, item.Content, inv)) > 0 {
		return true
	}
	return cfWarningLinked(warning.Links)
}

func cfWarningLinked(raw json.RawMessage) bool {
	var links []cfRecordLink
	if json.Unmarshal(raw, &links) != nil {
		return false
	}
	for _, item := range links {
		switch item.Kind {
		case "main", "lb", "dns_pool":
			return true
		}
	}
	return false
}
