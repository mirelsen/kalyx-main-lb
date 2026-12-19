package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/cloudflare"
	"kalyx/internal/storage"
)

const cfStatsBatch = 10

func (s *Server) snapshotStaleCFStats(ctx context.Context, settings storage.CFSettings) {
	if !settings.Enabled {
		return
	}
	_ = s.withCFLock(func() error {
		current, err := s.cfStore().GetCFSettings(ctx)
		if err != nil || !current.Enabled {
			return nil
		}
		zones, err := s.cfStore().ListCFZones(ctx, 0)
		if err != nil {
			return nil
		}
		wait := current.SyncIntervalMinutes
		if wait < 60 {
			wait = 60
		}
		done := 0
		for _, zone := range zones {
			if done >= cfStatsBatch {
				break
			}
			if zone.Status == "missing_remote" || strings.TrimSpace(zone.CFZoneID) == "" {
				continue
			}
			stat, err := s.cfStore().GetCFZoneStat(ctx, zone.ID)
			if err != nil {
				continue
			}
			if stat.CapturedAt != nil && time.Since(*stat.CapturedAt) < time.Duration(wait)*time.Minute {
				continue
			}
			_, _ = s.refreshCFZoneStat(ctx, zone)
			done++
		}
		return nil
	})
}

func (s *Server) cfGetStats(w http.ResponseWriter, r *http.Request, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if _, err := s.cfStore().GetCFZone(r.Context(), id); err != nil {
		writeCFCallErr(w, err)
		return
	}
	stat, err := s.cfStore().GetCFZoneStat(r.Context(), id)
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stat)
}

func (s *Server) cfRefreshStats(w http.ResponseWriter, r *http.Request, rawID string) {
	id, err := parseCFID(rawID)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	if err := s.cfRequireEnabled(r.Context()); err != nil {
		writeCFCallErr(w, err)
		return
	}
	var stat storage.CFZoneStat
	err = s.withCFLock(func() error {
		zone, err := s.cfStore().GetCFZone(r.Context(), id)
		if err != nil {
			return err
		}
		stat, err = s.refreshCFZoneStat(r.Context(), zone)
		return err
	})
	if stat.ZoneID == 0 && err != nil {
		writeCFCallErr(w, err)
		return
	}
	if err != nil && stat.LastError == "" {
		stat.LastError = clipCF(safeCFErr(err))
	}
	writeJSON(w, http.StatusOK, stat)
}

func (s *Server) refreshCFZoneStat(ctx context.Context, zone storage.CFZone) (storage.CFZoneStat, error) {
	current, err := s.cfStore().GetCFZoneStat(ctx, zone.ID)
	if err != nil {
		return storage.CFZoneStat{}, err
	}
	current.ZoneID = zone.ID
	saveErr := func(callErr error, token string) (storage.CFZoneStat, error) {
		msg := callErr.Error()
		if token != "" {
			msg = cloudflare.RedactToken(msg, token)
		}
		current.LastError = clipCF(msg)
		_ = s.cfStore().SaveCFZoneStat(ctx, current)
		return current, callErr
	}
	if strings.TrimSpace(zone.CFZoneID) == "" || zone.Status == "missing_remote" {
		return saveErr(errCFRecordMissing, "")
	}
	token, err := s.cfZoneToken(ctx, zone)
	if err != nil {
		return saveErr(err, token)
	}
	stats, err := s.cfClient().ZoneAnalytics(ctx, token, zone.CFZoneID)
	if err != nil {
		out, saveError := saveErr(err, token)
		token = ""
		return out, saveError
	}
	token = ""
	now := time.Now().UTC()
	current.CapturedAt = &now
	current.Requests = stats.Requests
	current.Bytes = stats.Bytes
	current.Threats = stats.Threats
	current.CachedRequests = stats.CachedRequests
	current.Uniques = stats.Uniques
	if stats.FirewallOK {
		current.FirewallEvents = stats.FirewallEvents
	}
	current.WindowLabel = stats.Window
	current.LastError = ""
	if err := s.cfStore().SaveCFZoneStat(ctx, current); err != nil {
		return current, err
	}
	return current, nil
}

func (s *Server) cfAddRecordToPool(w http.ResponseWriter, r *http.Request, user RequestUser, rawZone, rawRecord string) {
	zoneID, err := parseCFID(rawZone)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	recordID, err := parseCFID(rawRecord)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	rec, err := s.cfStore().GetCFRecord(r.Context(), recordID)
	if err != nil {
		writeCFCallErr(w, err)
		return
	}
	if rec.ZoneID != zoneID {
		http.Error(w, "cloudflare record not found", http.StatusNotFound)
		return
	}
	if rec.Status != "present" {
		writeCFCallErr(w, errCFRecordMissing)
		return
	}
	kind := strings.ToUpper(strings.TrimSpace(rec.Type))
	host := cfNormalizeHost(rec.Name)
	if (kind != "A" && kind != "AAAA" && kind != "CNAME") || !cfCacheHostOK(host) {
		writeCFCallErr(w, errCFPoolRecord)
		return
	}
	var req struct {
		Target   string `json:"target"`
		LBNodeID int64  `json:"lb_node_id"`
	}
	if !decodeCFJSON(w, r, &req) {
		return
	}
	var lbID *int64
	switch strings.ToLower(strings.TrimSpace(req.Target)) {
	case "main":
	case "lb":
		if req.LBNodeID <= 0 {
			writeCFCallErr(w, errCFPoolTarget)
			return
		}
		nodes, err := s.cfStore().ListLBNodes(r.Context())
		if err != nil {
			writeCFStoreErr(w, err)
			return
		}
		found := false
		for _, node := range nodes {
			if node.ID == req.LBNodeID {
				found = true
				break
			}
		}
		if !found {
			writeCFCallErr(w, errCFPoolTarget)
			return
		}
		id := req.LBNodeID
		lbID = &id
	default:
		writeCFCallErr(w, errCFPoolTarget)
		return
	}
	entries, err := s.cfStore().ListDNSEntries(r.Context())
	if err != nil {
		writeCFStoreErr(w, err)
		return
	}
	for _, item := range entries {
		if cfNormalizeHost(item.Hostname) == host && sameCFPoolTarget(item.LBNodeID, lbID) {
			writeCFCallErr(w, errCFPoolExists)
			return
		}
	}
	var owner *int64
	if lbID == nil && (user.Role == RoleReseller || user.Role == RoleSubreseller) {
		id := user.ID
		owner = &id
	}
	created, err := s.cfStore().CreateDNSEntry(r.Context(), storage.UpsertDNSEntryInput{
		Hostname:       host,
		LBNodeID:       lbID,
		OwnerUserID:    owner,
		OwnerUserIDSet: owner != nil,
		Weight:         1,
		State:          "DISABLED",
		Note:           "Cloudflare",
	})
	if err != nil {
		http.Error(w, "failed to create dns pool entry", http.StatusBadRequest)
		return
	}
	target := "main"
	if lbID != nil {
		target = "lb"
	}
	_ = s.cfStore().InsertAuditEvent(r.Context(), &user.ID, "CF_DNS_POOL_ADD", "dns_entry", strconv.FormatInt(created.ID, 10), r.RemoteAddr, r.UserAgent(), map[string]any{
		"hostname":       host,
		"target":         target,
		"lb_node_id":     req.LBNodeID,
		"zone_id":        zoneID,
		"record_id":      recordID,
		"dns_pool_write": true,
	})
	writeJSON(w, http.StatusOK, created)
}

func sameCFPoolTarget(a, b *int64) bool {
	left := int64(0)
	right := int64(0)
	if a != nil {
		left = *a
	}
	if b != nil {
		right = *b
	}
	return left == right
}
