package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

const slotSyncSnapshotTTL = 3 * time.Minute
const slotSyncOverflowGrace = 15 * time.Second

// slotSyncKeepCount allows one extra live TCP during overflow grace, then
// cuts back to max_connections so a second house/IP cannot keep streaming.
func slotSyncKeepCount(limit, liveCount int, since, now time.Time, grace time.Duration) (keep int, overLimit bool) {
	if limit <= 0 {
		if liveCount > 0 {
			return 0, true
		}
		return 0, false
	}
	if liveCount <= limit {
		return limit, false
	}
	if grace <= 0 {
		return limit, true
	}
	if since.IsZero() || now.Sub(since) < grace {
		return limit + 1, true
	}
	return limit, true
}

type slotSyncSnapshotEntry struct {
	LBKey           string
	LBID            string
	LineID          int64
	SlotID          string
	CurrentStreamID string
	LastSeen        time.Time
	ClientIP        string
	UAHash          string
	UpdatedAt       time.Time
}

type slotSyncCommand struct {
	Action string `json:"action"`
	LineID int64  `json:"line_id"`
	SlotID string `json:"slot_id"`
	Reason string `json:"reason,omitempty"`
}

func (s *Server) handleInternalNodeSlotSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.validateInternalToken(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req struct {
		LBID  string `json:"lb_id"`
		Name  string `json:"name"`
		Slots []struct {
			LineID          int64  `json:"line_id"`
			SlotID          string `json:"slot_id"`
			CurrentStreamID string `json:"current_stream_id"`
			LastSeen        string `json:"last_seen"`
			LBID            string `json:"lb_id"`
			ClientIP        string `json:"client_ip"`
			UAHash          string `json:"ua_hash"`
		} `json:"slots"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	lbID := strings.TrimSpace(req.LBID)
	lbName := strings.TrimSpace(req.Name)
	lbKey := lbID
	if lbKey == "" {
		lbKey = strings.ToLower(lbName)
	}
	if lbKey == "" {
		http.Error(w, "lb_id or name is required", http.StatusBadRequest)
		return
	}

	now := time.Now().UTC()
	currentLBSlots := map[string]slotSyncSnapshotEntry{}
	for _, raw := range req.Slots {
		lineID := raw.LineID
		slotID := strings.TrimSpace(raw.SlotID)
		if lineID <= 0 || slotID == "" {
			continue
		}
		lastSeen := now
		if parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(raw.LastSeen)); err == nil {
			lastSeen = parsed.UTC()
		}
		entryLBID := strings.TrimSpace(raw.LBID)
		if entryLBID == "" {
			entryLBID = lbID
		}
		currentLBSlots[slotID] = slotSyncSnapshotEntry{
			LBKey:           lbKey,
			LBID:            entryLBID,
			LineID:          lineID,
			SlotID:          slotID,
			CurrentStreamID: strings.TrimSpace(raw.CurrentStreamID),
			LastSeen:        lastSeen,
			ClientIP:        strings.TrimSpace(raw.ClientIP),
			UAHash:          strings.TrimSpace(raw.UAHash),
			UpdatedAt:       now,
		}
	}

	s.slotSyncMu.Lock()
	if s.lbSlotSnapshots == nil {
		s.lbSlotSnapshots = map[string]map[string]slotSyncSnapshotEntry{}
	}
	s.lbSlotSnapshots[lbKey] = currentLBSlots

	// Prune stale LB snapshots to prevent stale global overcounts.
	for key, slots := range s.lbSlotSnapshots {
		latest := time.Time{}
		for _, item := range slots {
			if item.UpdatedAt.After(latest) {
				latest = item.UpdatedAt
			}
		}
		if latest.IsZero() || now.Sub(latest) > slotSyncSnapshotTTL {
			delete(s.lbSlotSnapshots, key)
		}
	}

	perLine := map[int64][]slotSyncSnapshotEntry{}
	lineIDs := make([]int64, 0)
	seenLine := map[int64]bool{}
	totalSlots := 0
	for _, lbSlots := range s.lbSlotSnapshots {
		for _, entry := range lbSlots {
			if entry.LineID <= 0 || strings.TrimSpace(entry.SlotID) == "" {
				continue
			}
			totalSlots++
			perLine[entry.LineID] = append(perLine[entry.LineID], entry)
			if !seenLine[entry.LineID] {
				seenLine[entry.LineID] = true
				lineIDs = append(lineIDs, entry.LineID)
			}
		}
	}
	s.slotSyncMu.Unlock()

	limits := map[int64]int{}
	if len(lineIDs) > 0 {
		if out, err := s.repo.GetLineMaxConnectionsByIDs(r.Context(), lineIDs); err == nil {
			limits = out
		}
	}

	overflowByLB := map[string][]slotSyncCommand{}
	globalCounts := map[int64]int{}
	for lineID, items := range perLine {
		if lineID <= 0 {
			continue
		}
		globalCounts[lineID] = len(items)
		limit := limits[lineID]
		if limit < 0 {
			limit = 0
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].LastSeen.Equal(items[j].LastSeen) {
				if items[i].LBKey == items[j].LBKey {
					return items[i].SlotID < items[j].SlotID
				}
				return items[i].LBKey < items[j].LBKey
			}
			return items[i].LastSeen.After(items[j].LastSeen)
		})
		if limit <= 0 {
			for _, item := range items {
				overflowByLB[item.LBKey] = append(overflowByLB[item.LBKey], slotSyncCommand{
					Action: "kill_slot",
					LineID: lineID,
					SlotID: item.SlotID,
					Reason: "max_connections_exceeded",
				})
			}
			continue
		}
		s.slotOverflowMu.Lock()
		if s.slotOverflowSince == nil {
			s.slotOverflowSince = map[int64]time.Time{}
		}
		since := s.slotOverflowSince[lineID]
		keep, overLimit := slotSyncKeepCount(limit, len(items), since, now, slotSyncOverflowGrace)
		if overLimit {
			if since.IsZero() {
				s.slotOverflowSince[lineID] = now
			}
		} else {
			delete(s.slotOverflowSince, lineID)
		}
		s.slotOverflowMu.Unlock()
		if len(items) <= keep {
			continue
		}
		for _, item := range items[keep:] {
			overflowByLB[item.LBKey] = append(overflowByLB[item.LBKey], slotSyncCommand{
				Action: "kill_slot",
				LineID: lineID,
				SlotID: item.SlotID,
				Reason: "max_connections_exceeded",
			})
		}
	}

	if len(globalCounts) > 0 {
		nowUTC := time.Now().UTC()
		s.sessionCountsMu.Lock()
		if s.sessionCounts == nil {
			s.sessionCounts = map[int64]int{}
		}
		if s.sessionCountsAt == nil {
			s.sessionCountsAt = map[int64]time.Time{}
		}
		for lineID, count := range globalCounts {
			s.sessionCounts[lineID] = count
			s.sessionCountsAt[lineID] = nowUTC
		}
		s.sessionCountsMu.Unlock()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "ok",
		"lb_id":              firstNonEmpty(strings.TrimSpace(lbID), lbKey),
		"received_slots":     len(currentLBSlots),
		"active_lines":       len(globalCounts),
		"active_slots_total": totalSlots,
		"commands":           overflowByLB[lbKey],
	})
}
