package monitor

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type LBNode struct {
	ID int64
}

type Snapshot struct {
	PerLine     map[int64]int
	CollectedAt time.Time
}

type EngineConfig struct {
	PollInterval  time.Duration
	RequestTimeout time.Duration
	MaxSnapshotAge time.Duration
}

type listNodesFn func(ctx context.Context) ([]LBNode, error)
type fetchMetricsFn func(ctx context.Context, lbID int64) (string, error)

type Engine struct {
	cfg          EngineConfig
	listNodes    listNodesFn
	fetchMetrics fetchMetricsFn

	mu       sync.RWMutex
	snapshot Snapshot
}

var lbActiveSessionsMetricRe = regexp.MustCompile(`kalyx_lb_active_sessions_per_line\{line_id="([0-9]+)"\}\s+([0-9]+)`)

func NewEngine(cfg EngineConfig, listNodes listNodesFn, fetchMetrics fetchMetricsFn) *Engine {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 3 * time.Second
	}
	if cfg.MaxSnapshotAge <= 0 {
		cfg.MaxSnapshotAge = 6 * time.Second
	}
	return &Engine{
		cfg:          cfg,
		listNodes:    listNodes,
		fetchMetrics: fetchMetrics,
		snapshot: Snapshot{
			PerLine:     map[int64]int{},
			CollectedAt: time.Time{},
		},
	}
}

func (e *Engine) Run(ctx context.Context) {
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

func (e *Engine) Snapshot() (map[int64]int, bool) {
	return e.SnapshotWithAge(e.cfg.MaxSnapshotAge)
}

func (e *Engine) SnapshotWithAge(maxAge time.Duration) (map[int64]int, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.snapshot.CollectedAt.IsZero() {
		return map[int64]int{}, false
	}
	if maxAge > 0 && time.Since(e.snapshot.CollectedAt) > maxAge {
		return map[int64]int{}, false
	}
	out := make(map[int64]int, len(e.snapshot.PerLine))
	for lineID, count := range e.snapshot.PerLine {
		out[lineID] = count
	}
	return out, true
}

func (e *Engine) refreshOnce(parent context.Context) {
	if e.listNodes == nil || e.fetchMetrics == nil {
		return
	}
	listCtx, listCancel := context.WithTimeout(parent, e.cfg.RequestTimeout)
	nodes, err := e.listNodes(listCtx)
	listCancel()
	if err != nil {
		return
	}
	agg := map[int64]int{}
	var aggMu sync.Mutex
	var wg sync.WaitGroup
	successes := 0
	for _, node := range nodes {
		nodeID := node.ID
		if nodeID <= 0 {
			continue
		}
		wg.Add(1)
		go func(lbID int64) {
			defer wg.Done()
			nodeCtx, nodeCancel := context.WithTimeout(parent, e.cfg.RequestTimeout)
			raw, fetchErr := e.fetchMetrics(nodeCtx, lbID)
			nodeCancel()
			if fetchErr != nil {
				return
			}
			perNode := parseLBActiveSessionsMetrics(raw)
			aggMu.Lock()
			successes++
			for lineID, count := range perNode {
				agg[lineID] += count
			}
			aggMu.Unlock()
		}(nodeID)
	}
	wg.Wait()
	if successes == 0 {
		return
	}
	e.mu.Lock()
	e.snapshot = Snapshot{
		PerLine:     agg,
		CollectedAt: time.Now().UTC(),
	}
	e.mu.Unlock()
}

func parseLBActiveSessionsMetrics(raw string) map[int64]int {
	out := map[int64]int{}
	for _, match := range lbActiveSessionsMetricRe.FindAllStringSubmatch(raw, -1) {
		if len(match) < 3 {
			continue
		}
		lineID, errID := strconv.ParseInt(strings.TrimSpace(match[1]), 10, 64)
		count, errCount := strconv.Atoi(strings.TrimSpace(match[2]))
		if errID != nil || errCount != nil || lineID <= 0 || count <= 0 {
			continue
		}
		out[lineID] += count
	}
	return out
}
