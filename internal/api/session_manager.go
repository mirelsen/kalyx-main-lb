package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if req.TTLSeconds <= 0 {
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
		LineID:         req.LineID,
		StreamID:       strings.TrimSpace(req.StreamID),
		SessionID:      strings.TrimSpace(req.SessionID),
		ClientIP:       strings.TrimSpace(req.ClientIP),
		UserAgent:      strings.TrimSpace(req.UserAgent),
		LBID:           strings.TrimSpace(req.LBID),
		MaxConnections: maxConnections,
		TTL:            ttl,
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
	trySessionManager := s.cfg.SessionManagerEnabled && s.cfg.SessionManagerPresence && s.sessionClient != nil && s.sessionClient.Enabled()
	if trySessionManager {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
		defer cancel()
		counts, err := s.sessionClient.Counts(cctx, lineIDs)
		if err == nil {
			now := time.Now().UTC()
			s.sessionCountsMu.Lock()
			for lineID, count := range counts {
				if lineID <= 0 {
					continue
				}
				if count < 0 {
					count = 0
				}
				s.sessionCounts[lineID] = count
				s.sessionCountsAt[lineID] = now
			}
			s.sessionCountsMu.Unlock()
			return counts, nil
		}
		// Presence mode is session-manager authoritative. On transient errors, reuse
		// last good session-manager snapshot to keep UI stable.
		s.sessionCountsMu.RLock()
		cached := map[int64]int{}
		for _, lineID := range lineIDs {
			if lineID <= 0 {
				continue
			}
			if seenAt, ok := s.sessionCountsAt[lineID]; ok && time.Since(seenAt) <= 30*time.Second {
				cached[lineID] = s.sessionCounts[lineID]
			}
		}
		s.sessionCountsMu.RUnlock()
		if len(cached) > 0 {
			return cached, nil
		}
		return map[int64]int{}, err
	}
	legacy, legacyErr := s.getLBActiveSessionsByLineCached(ctx)
	if legacyErr != nil {
		return map[int64]int{}, legacyErr
	}
	out := map[int64]int{}
	for _, lineID := range lineIDs {
		if lineID <= 0 {
			continue
		}
		count := legacy[lineID]
		if count < 0 {
			count = 0
		}
		out[lineID] = count
	}
	if s.cfg.SessionManagerEnabled && s.cfg.SessionManagerShadow && s.sessionClient != nil && s.sessionClient.Enabled() {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
		defer cancel()
		if counts, err := s.sessionClient.Counts(cctx, lineIDs); err == nil {
			for _, lineID := range lineIDs {
				if counts[lineID] != out[lineID] {
					log.Printf("session-manager shadow drift line_id=%d sm=%d legacy=%d", lineID, counts[lineID], out[lineID])
				}
			}
		}
	}
	return out, nil
}

func (s *Server) fetchSessionPresence(ctx context.Context, lineIDs []int64) (map[int64]sessionmanager.PresenceEntry, error) {
	if len(lineIDs) == 0 {
		return map[int64]sessionmanager.PresenceEntry{}, nil
	}
	if s.cfg.SessionManagerEnabled && s.cfg.SessionManagerPresence && s.sessionClient != nil && s.sessionClient.Enabled() {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.SessionManagerTimeoutMS)*time.Millisecond)
		defer cancel()
		out, err := s.sessionClient.Presence(cctx, lineIDs)
		if err == nil {
			return out, nil
		}
		return map[int64]sessionmanager.PresenceEntry{}, err
	}
	counts, err := s.fetchSessionCounts(ctx, lineIDs)
	if err != nil {
		return nil, err
	}
	out := map[int64]sessionmanager.PresenceEntry{}
	for _, lineID := range lineIDs {
		count := counts[lineID]
		if count < 0 {
			count = 0
		}
		out[lineID] = sessionmanager.PresenceEntry{
			LineID:      lineID,
			ActiveCount: count,
			Online:      count > 0,
		}
	}
	return out, nil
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
