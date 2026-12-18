package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type CFZoneStat struct {
	ZoneID         int64      `json:"zone_id"`
	CapturedAt     *time.Time `json:"captured_at,omitempty"`
	Requests       int64      `json:"requests"`
	Bytes          int64      `json:"bytes"`
	Threats        int64      `json:"threats"`
	CachedRequests int64      `json:"cached_requests"`
	Uniques        int64      `json:"uniques"`
	FirewallEvents int64      `json:"firewall_events"`
	WindowLabel    string     `json:"window"`
	LastError      string     `json:"error"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func (r *Repository) GetCFZoneStat(ctx context.Context, zoneID int64) (CFZoneStat, error) {
	var item CFZoneStat
	var captured sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT zone_id, captured_at, requests, bytes, threats, cached_requests, uniques, firewall_events, window_label, last_error, updated_at
FROM cf_zone_stats
WHERE zone_id = $1
`, zoneID).Scan(
		&item.ZoneID,
		&captured,
		&item.Requests,
		&item.Bytes,
		&item.Threats,
		&item.CachedRequests,
		&item.Uniques,
		&item.FirewallEvents,
		&item.WindowLabel,
		&item.LastError,
		&item.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return CFZoneStat{ZoneID: zoneID}, nil
	}
	if err != nil {
		return CFZoneStat{}, err
	}
	if captured.Valid {
		t := captured.Time
		item.CapturedAt = &t
	}
	return item, nil
}

func (r *Repository) SaveCFZoneStat(ctx context.Context, item CFZoneStat) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO cf_zone_stats (
    zone_id, captured_at, requests, bytes, threats, cached_requests, uniques,
    firewall_events, window_label, last_error, updated_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW())
ON CONFLICT (zone_id) DO UPDATE SET
    captured_at = EXCLUDED.captured_at,
    requests = EXCLUDED.requests,
    bytes = EXCLUDED.bytes,
    threats = EXCLUDED.threats,
    cached_requests = EXCLUDED.cached_requests,
    uniques = EXCLUDED.uniques,
    firewall_events = EXCLUDED.firewall_events,
    window_label = EXCLUDED.window_label,
    last_error = EXCLUDED.last_error,
    updated_at = NOW()
`, item.ZoneID, item.CapturedAt, item.Requests, item.Bytes, item.Threats, item.CachedRequests, item.Uniques, item.FirewallEvents, item.WindowLabel, item.LastError)
	return err
}
