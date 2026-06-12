package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kalyx/internal/monitor"
	"kalyx/internal/sessionmanager"
)

func (s *Server) handleInternalSessionOpenOrRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.cfg.SessionManagerEnabled || s.sessionClient == nil || !s.sessionClient.Enabled() {
		http.Error(w, "session manager disabled", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		LineID         int64  `json:"line_id"`
		StreamID       string `json:"stream_id"`
		SessionID      string `json:"session_id"`
		ClientIP       string `json:"client_ip"`
		UserAgent      string `json:"user_agent"`
		LBID           string `json:"lb_id"`
		MaxConnections int    `json:"max_connections"`
		TTLSeconds     int    `json:"ttl_seconds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	timeoutSettings := s.currentUserTimeoutSettingsState(r.Context())
	ttl := time.Duration(timeoutSettings.IdleTimeoutSec) * time.Second
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	// Enforce authoritative max_connections from DB to avoid stale JWT claims.
	maxConnections := req.MaxConnections
	if maxConnections <= 0 {
		maxConnections = 1
	}
	if req.LineID > 0 {
		if line, err := s.repo.GetLineByID(r.Context(), req.LineID); err == nil {
			if line.MaxConnections > 0 {
				maxConnections = line.MaxConnections
			}
		}
	}
	out, err := s.sessionClient.OpenOrRefresh(r.Context(), sessionmanager.OpenOrRefreshInput{
		LineID:          req.LineID,
		StreamID:        strings.TrimSpace(req.StreamID),
		SessionID:       strings.TrimSpace(req.SessionID),
		ClientIP:        strings.TrimSpace(req.ClientIP),
		UserAgent:       strings.TrimSpace(req.UserAgent),
		LBID:            strings.TrimSpace(req.LBID),
		MaxConnections:  maxConnections,
		TTL:             ttl,
		AbsoluteTimeout: time.Duration(timeoutSettings.AbsoluteTimeoutMin) * time.Minute,
		KickoutBlock:    time.Duration(timeoutSettings.KickoutBlockSec) * time.Second,
	})
	if err != nil {
		http.Error(w, "failed to open session", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleInternalSessionClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !s.cfg.SessionManagerEnabled || s.sessionClient == nil || !s.sessionClient.Enabled() {
		http.Error(w, "session manager disabled", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		LineID    int64  `json:"line_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	count, err := s.sessionClient.CloseSession(r.Context(), req.LineID, req.SessionID)
	if err != nil {
		http.Error(w, "failed to close session", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"line_id":      req.LineID,
		"active_count": count,
	})
}

func (s *Server) handleInternalSessionCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineIDs := parseLineIDsCSV(r.URL.Query().Get("line_ids"))
	counts, err := s.fetchSessionCounts(r.Context(), lineIDs)
	if err != nil {
		http.Error(w, "failed to load counts", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
}

func (s *Server) handleInternalSessionPresence(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	lineIDs := parseLineIDsCSV(r.URL.Query().Get("line_ids"))
	presence, err := s.fetchSessionPresence(r.Context(), lineIDs)
	if err != nil {
		http.Error(w, "failed to load presence", http.StatusBadGateway)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"presence": presence})
}

func (s *Server) fetchSessionCounts(ctx context.Context, lineIDs []int64) (map[int64]int, error) {
	if len(lineIDs) == 0 {
		return map[int64]int{}, nil
	}
	out := map[int64]int{}
	applyCount := func(lineID int64, value int) {
		if lineID <= 0 {
			return
		}
		if value < 0 {
			value = 0
		}
		if prev, exists := out[lineID]; !exists || value > prev {
			out[lineID] = value
		}
	}
	if snapshot, ok := s.fetchUserMonitorSnapshot(); ok {
		for _, lineID := range lineIDs {
			if lineID <= 0 {
				continue
			}
			item := snapshot[lineID]
			applyCount(lineID, item.ActiveCount)
		}
	}
	legacy, legacyErr := s.getLBActiveSessionsByLineCached(ctx)
	if legacyErr == nil {
		for _, lineID := range lineIDs {
			if lineID <= 0 {
				continue
			}
			applyCount(lineID, legacy[lineID])
		}
		return out, nil
	}

	// Fallback: session-manager counts if LB live metrics are temporarily unavailable.
	if s.cfg.SessionManagerEnabled && s.sessionClient != nil && s.sessionClient.Enabled() {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
		defer cancel()
		counts, err := s.sessionClient.Counts(cctx, lineIDs)
		if err == nil {
			for _, lineID := range lineIDs {
				if lineID <= 0 {
					continue
				}
				applyCount(lineID, counts[lineID])
			}
			for _, lineID := range lineIDs {
				if lineID <= 0 {
					continue
				}
				if _, ok := out[lineID]; !ok {
					out[lineID] = 0
				}
			}
			return out, nil
		}
		if len(out) > 0 {
			// Keep already available telemetry (e.g. user monitor snapshot)
			// when one backend source is temporarily unavailable.
			for _, lineID := range lineIDs {
				if lineID <= 0 {
					continue
				}
				if _, ok := out[lineID]; !ok {
					out[lineID] = 0
				}
			}
			return out, nil
		}
		return map[int64]int{}, err
	}
	if len(out) > 0 {
		for _, lineID := range lineIDs {
			if lineID <= 0 {
				continue
			}
			if _, ok := out[lineID]; !ok {
				out[lineID] = 0
			}
		}
		return out, nil
	}
	return map[int64]int{}, legacyErr
}

func (s *Server) fetchUserMonitorSnapshot() (map[int64]monitor.UserPresence, bool) {
	if s.userMonitor == nil {
		return nil, false
	}
	return s.userMonitor.SnapshotWithAge(20 * time.Second)
}

func (s *Server) fetchSessionPresence(ctx context.Context, lineIDs []int64) (map[int64]sessionmanager.PresenceEntry, error) {
	if len(lineIDs) == 0 {
		return map[int64]sessionmanager.PresenceEntry{}, nil
	}
	counts, err := s.fetchSessionCounts(ctx, lineIDs)
	if err != nil {
		return nil, err
	}
	presence := map[int64]sessionmanager.PresenceEntry{}
	for _, lineID := range lineIDs {
		count := counts[lineID]
		if count < 0 {
			count = 0
		}
		presence[lineID] = sessionmanager.PresenceEntry{
			LineID:      lineID,
			ActiveCount: count,
			Online:      count > 0,
		}
	}
	return presence, nil
}

func (s *Server) fetchSessionSlots(ctx context.Context, lineIDs []int64) (map[int64][]sessionmanager.ConnectionSlot, error) {
	if len(lineIDs) == 0 {
		return map[int64][]sessionmanager.ConnectionSlot{}, nil
	}
	if s.cfg.SessionManagerEnabled && s.sessionClient != nil && s.sessionClient.Enabled() {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
		defer cancel()
		return s.sessionClient.Slots(cctx, lineIDs)
	}
	return map[int64][]sessionmanager.ConnectionSlot{}, nil
}

func parseLineIDsCSV(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int64, 0, len(parts))
	seen := map[int64]bool{}
	for _, part := range parts {
		n, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}
