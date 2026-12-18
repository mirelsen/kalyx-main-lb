package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrCFZoneNotFound = errors.New("cloudflare zone not found")
var ErrCFWarningNotFound = errors.New("cloudflare warning not found")
var ErrCFRecordNotFound = errors.New("cloudflare record not found")

type CFRecord struct {
	ID           int64      `json:"id"`
	ZoneID       int64      `json:"zone_id"`
	CFRecordID   string     `json:"cf_record_id"`
	Type         string     `json:"type"`
	Name         string     `json:"name"`
	Content      string     `json:"content"`
	TTL          int        `json:"ttl"`
	Proxied      *bool      `json:"proxied,omitempty"`
	Priority     *int       `json:"priority,omitempty"`
	Status       string     `json:"status"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty"`
}

type CFWarning struct {
	ID          int64           `json:"id"`
	ZoneID      int64           `json:"zone_id"`
	CFRecordID  string          `json:"cf_record_id"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Before      json.RawMessage `json:"before"`
	After       json.RawMessage `json:"after"`
	Links       json.RawMessage `json:"links"`
	CreatedAt   time.Time       `json:"created_at"`
	DismissedAt *time.Time      `json:"dismissed_at,omitempty"`
}

func (r *Repository) GetCFZone(ctx context.Context, id int64) (CFZone, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT id, account_id, cf_zone_id, name, status, paused, zone_type, plan_name, plan_legacy_id,
       nameservers, original_nameservers, last_synced_at
FROM cf_zones
WHERE id = $1
`, id)
	item, err := scanCFZone(row)
	if errors.Is(err, sql.ErrNoRows) {
		return CFZone{}, ErrCFZoneNotFound
	}
	return item, err
}

func (r *Repository) ListCFRecords(ctx context.Context, zoneID int64) ([]CFRecord, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, zone_id, cf_record_id, record_type, name, content, ttl, proxied, priority, status, last_synced_at
FROM cf_records
WHERE zone_id = $1
ORDER BY name, record_type, id
`, zoneID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CFRecord{}
	for rows.Next() {
		item, err := scanCFRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertCFRecord(ctx context.Context, item CFRecord) error {
	synced := time.Now().UTC()
	if item.LastSyncedAt != nil {
		synced = item.LastSyncedAt.UTC()
	}
	var proxied any
	if item.Proxied != nil {
		proxied = *item.Proxied
	}
	var priority any
	if item.Priority != nil {
		priority = *item.Priority
	}
	status := strings.TrimSpace(item.Status)
	if status == "" {
		status = "present"
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO cf_records (
    zone_id, cf_record_id, record_type, name, content, ttl, proxied, priority, status, last_synced_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NOW()
)
ON CONFLICT (zone_id, cf_record_id) DO UPDATE SET
    record_type = EXCLUDED.record_type,
    name = EXCLUDED.name,
    content = EXCLUDED.content,
    ttl = EXCLUDED.ttl,
    proxied = EXCLUDED.proxied,
    priority = EXCLUDED.priority,
    status = EXCLUDED.status,
    last_synced_at = EXCLUDED.last_synced_at,
    updated_at = NOW()
`, item.ZoneID, item.CFRecordID, item.Type, item.Name, item.Content, item.TTL, proxied, priority, status, synced)
	return err
}

func (r *Repository) MarkCFRecordsMissing(ctx context.Context, zoneID int64, seen []string) error {
	if len(seen) == 0 {
		_, err := r.db.ExecContext(ctx, `
UPDATE cf_records
SET status = 'missing_remote', updated_at = NOW()
WHERE zone_id = $1 AND status <> 'missing_remote'
`, zoneID)
		return err
	}
	args := []any{zoneID}
	holders := make([]string, len(seen))
	for i, id := range seen {
		args = append(args, id)
		holders[i] = fmt.Sprintf("$%d", i+2)
	}
	query := fmt.Sprintf(`
UPDATE cf_records
SET status = 'missing_remote', updated_at = NOW()
WHERE zone_id = $1 AND cf_record_id NOT IN (%s) AND status <> 'missing_remote'
`, strings.Join(holders, ","))
	_, err := r.db.ExecContext(ctx, query, args...)
	return err
}

func (r *Repository) InsertCFWarning(ctx context.Context, item CFWarning) error {
	before := string(item.Before)
	if strings.TrimSpace(before) == "" {
		before = "{}"
	}
	after := string(item.After)
	if strings.TrimSpace(after) == "" {
		after = "{}"
	}
	links := string(item.Links)
	if strings.TrimSpace(links) == "" {
		links = "[]"
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO cf_record_warnings (zone_id, cf_record_id, name, kind, before_json, after_json, links)
VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, $7::jsonb)
`, item.ZoneID, item.CFRecordID, item.Name, item.Kind, before, after, links)
	return err
}

func (r *Repository) ListCFWarnings(ctx context.Context, zoneID int64) ([]CFWarning, error) {
	query := `
SELECT id, zone_id, cf_record_id, name, kind, before_json, after_json, links, created_at, dismissed_at
FROM cf_record_warnings
WHERE dismissed_at IS NULL
`
	args := []any{}
	if zoneID > 0 {
		query += ` AND zone_id = $1`
		args = append(args, zoneID)
	}
	query += ` ORDER BY id DESC`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CFWarning{}
	for rows.Next() {
		item, err := scanCFWarning(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetCFRecord(ctx context.Context, id int64) (CFRecord, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT id, zone_id, cf_record_id, record_type, name, content, ttl, proxied, priority, status, last_synced_at
FROM cf_records
WHERE id = $1
`, id)
	item, err := scanCFRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return CFRecord{}, ErrCFRecordNotFound
	}
	return item, err
}

func (r *Repository) DeleteCFRecord(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM cf_records WHERE id = $1`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCFRecordNotFound
	}
	return nil
}

func (r *Repository) GetCFWarning(ctx context.Context, id int64) (CFWarning, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT id, zone_id, cf_record_id, name, kind, before_json, after_json, links, created_at, dismissed_at
FROM cf_record_warnings
WHERE id = $1
`, id)
	item, err := scanCFWarning(row)
	if errors.Is(err, sql.ErrNoRows) {
		return CFWarning{}, ErrCFWarningNotFound
	}
	return item, err
}

func (r *Repository) DeleteCFWarningsForRecord(ctx context.Context, zoneID int64, cfRecordID string) error {
	_, err := r.db.ExecContext(ctx, `
DELETE FROM cf_record_warnings
WHERE zone_id = $1 AND cf_record_id = $2
`, zoneID, cfRecordID)
	return err
}

func (r *Repository) DismissCFWarning(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `
UPDATE cf_record_warnings
SET dismissed_at = NOW()
WHERE id = $1 AND dismissed_at IS NULL
`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCFWarningNotFound
	}
	return nil
}

func scanCFRecord(sc interface{ Scan(...any) error }) (CFRecord, error) {
	var item CFRecord
	var proxied sql.NullBool
	var priority sql.NullInt64
	var synced sql.NullTime
	err := sc.Scan(
		&item.ID, &item.ZoneID, &item.CFRecordID, &item.Type, &item.Name, &item.Content,
		&item.TTL, &proxied, &priority, &item.Status, &synced,
	)
	if err != nil {
		return CFRecord{}, err
	}
	if proxied.Valid {
		value := proxied.Bool
		item.Proxied = &value
	}
	if priority.Valid {
		value := int(priority.Int64)
		item.Priority = &value
	}
	item.LastSyncedAt = nullTimePtr(synced)
	return item, nil
}

func scanCFWarning(sc interface{ Scan(...any) error }) (CFWarning, error) {
	var item CFWarning
	var before, after, links []byte
	var dismissed sql.NullTime
	err := sc.Scan(
		&item.ID, &item.ZoneID, &item.CFRecordID, &item.Name, &item.Kind,
		&before, &after, &links, &item.CreatedAt, &dismissed,
	)
	if err != nil {
		return CFWarning{}, err
	}
	item.Before = json.RawMessage(before)
	item.After = json.RawMessage(after)
	item.Links = json.RawMessage(links)
	item.DismissedAt = nullTimePtr(dismissed)
	return item, nil
}
