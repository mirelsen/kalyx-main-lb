package monitor

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"kalyx/internal/sessionmanager"
)

type UserPresence struct {
	LineID          int64
	ActiveCount     int
	Online          bool
	CurrentStreamID int64
	LastSeenUnixMs  int64
}

type UserPresenceSnapshot struct {
	PerLine     map[int64]UserPresence
	CollectedAt time.Time
}

type UserPresenceConfig struct {
	PollInterval   time.Duration
	RequestTimeout time.Duration
	MaxSnapshotAge time.Duration
	OfflineGrace   time.Duration
}

type listLineIDsFn func(ctx context.Context) ([]int64, error)
type fetchSlotsFn func(ctx context.Context, lineIDs []int64) (map[int64][]sessionmanager.ConnectionSlot, error)

type UserPresenceEngine struct {
	cfg        UserPresenceConfig
	listLines  listLineIDsFn
	fetchSlots fetchSlotsFn

	mu       sync.RWMutex
	snapshot UserPresenceSnapshot
}

func NewUserPresenceEngine(cfg UserPresenceConfig, listLines listLineIDsFn, fetchSlots fetchSlotsFn) *UserPresenceEngine {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 3 * time.Second
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 1200 * time.Millisecond
	}
	if cfg.MaxSnapshotAge <= 0 {
		cfg.MaxSnapshotAge = 12 * time.Second
	}
	if cfg.OfflineGrace <= 0 {
		cfg.OfflineGrace = 15 * time.Second
	}
	return &UserPresenceEngine{
		cfg:        cfg,
		listLines:  listLines,
		fetchSlots: fetchSlots,
		snapshot: UserPresenceSnapshot{
			PerLine:     map[int64]UserPresence{},
			CollectedAt: time.Time{},
		},
	}
}

func (e *UserPresenceEngine) Run(ctx context.Context) {
	e.refreshOnce(ctx)
	ticker := time.NewTicker(e.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.refreshOnce(ctx)
		}
	}
}

func (e *UserPresenceEngine) Snapshot() (map[int64]UserPresence, bool) {
	return e.SnapshotWithAge(e.cfg.MaxSnapshotAge)
}

func (e *UserPresenceEngine) SnapshotWithAge(maxAge time.Duration) (map[int64]UserPresence, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.snapshot.CollectedAt.IsZero() {
		return map[int64]UserPresence{}, false
	}
	if maxAge > 0 && time.Since(e.snapshot.CollectedAt) > maxAge {
		return map[int64]UserPresence{}, false
	}
	out := make(map[int64]UserPresence, len(e.snapshot.PerLine))
	for lineID, item := range e.snapshot.PerLine {
		out[lineID] = item
	}
	return out, true
}

func (e *UserPresenceEngine) refreshOnce(parent context.Context) {
	if e.listLines == nil || e.fetchSlots == nil {
		return
	}
	listCtx, listCancel := context.WithTimeout(parent, e.cfg.RequestTimeout)
	lineIDs, err := e.listLines(listCtx)
	listCancel()
	if err != nil {
		return
	}
	cleanIDs := uniqueLineIDs(lineIDs)
	now := time.Now().UTC()
	if len(cleanIDs) == 0 {
		e.mu.Lock()
		e.snapshot = UserPresenceSnapshot{
			PerLine:     map[int64]UserPresence{},
			CollectedAt: now,
		}
		e.mu.Unlock()
		return
	}

	slotCtx, slotCancel := context.WithTimeout(parent, e.cfg.RequestTimeout)
	slotsByLine, fetchErr := e.fetchSlots(slotCtx, cleanIDs)
	slotCancel()
	if fetchErr != nil {
		return
	}

	next := make(map[int64]UserPresence, len(cleanIDs))
	for _, lineID := range cleanIDs {
		pres := UserPresence{
			LineID:      lineID,
			ActiveCount: 0,
			Online:      false,
		}
		slots := slotsByLine[lineID]
		if len(slots) > 0 {
			latestSeen := int64(0)
			latestStreamID := int64(0)
			active := 0
			for _, slot := range slots {
				if !strings.EqualFold(strings.TrimSpace(slot.State), "ACTIVE") {
					continue
				}
				active++
				seen := slot.LastSeenUnixMs
				if seen <= 0 {
					seen = now.UnixMilli()
				}
				if seen >= latestSeen {
					latestSeen = seen
					latestStreamID = parseInt64(slot.StreamID)
				}
			}
			if active > 0 {
				pres.ActiveCount = active
				pres.Online = true
				pres.LastSeenUnixMs = latestSeen
				pres.CurrentStreamID = latestStreamID
			}
		}
		next[lineID] = pres
	}

	e.mu.Lock()
	prev := e.snapshot
	if !prev.CollectedAt.IsZero() && e.cfg.OfflineGrace > 0 {
		for lineID, current := range next {
			if current.Online {
				continue
			}
			prevItem, ok := prev.PerLine[lineID]
			if !ok || !prevItem.Online {
				continue
			}
			lastSeen := prevItem.LastSeenUnixMs
			if lastSeen <= 0 {
				lastSeen = prev.CollectedAt.UnixMilli()
			}
			if lastSeen <= 0 {
				continue
			}
			if now.UnixMilli()-lastSeen > e.cfg.OfflineGrace.Milliseconds() {
				continue
			}
			// Smooth transient drops to avoid ONLINE/OFFLINE flapping in UI.
			next[lineID] = prevItem
		}
	}
	e.snapshot = UserPresenceSnapshot{
		PerLine:     next,
		CollectedAt: now,
	}
	e.mu.Unlock()
}

func uniqueLineIDs(in []int64) []int64 {
	if len(in) == 0 {
		return nil
	}
	out := make([]int64, 0, len(in))
	seen := map[int64]bool{}
	for _, id := range in {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func parseInt64(raw string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	return n
}
