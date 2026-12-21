package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type DNSEntry struct {
	ID            int64      `json:"id"`
	Hostname      string     `json:"hostname"`
	LBNodeID      *int64     `json:"lb_node_id,omitempty"`
	LBNodeName    string     `json:"lb_node_name,omitempty"`
	ProxyNodeID   *int64     `json:"proxy_node_id,omitempty"`
	ProxyNodeName string     `json:"proxy_node_name,omitempty"`
	OwnerUserID   *int64     `json:"owner_user_id,omitempty"`
	OwnerUsername string     `json:"owner_username_cache,omitempty"`
	OwnerRole     string     `json:"owner_role,omitempty"`
	Note          string     `json:"note,omitempty"`
	Weight        int        `json:"weight"`
	State         string     `json:"state"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
	LastOKAt      *time.Time `json:"last_ok_at,omitempty"`
	FailCount     int        `json:"fail_count"`
}

type UpsertDNSEntryInput struct {
	Hostname       string
	LBNodeID       *int64
	ProxyNodeID    *int64
	OwnerUserID    *int64
	OwnerUserIDSet bool
	Note           string
	NoteSet        bool
	Weight         int
	State          string
	CooldownUntil  *time.Time
}

type DNSRotateSetting struct {
	NodeScope       string     `json:"node_scope"`
	Enabled         bool       `json:"enabled"`
	IntervalMinutes int        `json:"interval_minutes"`
	LastRotatedAt   *time.Time `json:"last_rotated_at,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (r *Repository) ListDNSEntries(ctx context.Context) ([]DNSEntry, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT d.id, d.hostname, d.lb_node_id, COALESCE(n.name, ''), d.proxy_node_id, COALESCE(p.name, ''), d.owner_user_id, COALESCE(u.username, ''), COALESCE(u.role, ''), COALESCE(d.note, ''), d.weight, d.state, d.cooldown_until, d.last_ok_at, d.fail_count
FROM dns_entries d
LEFT JOIN lb_nodes n ON n.id = d.lb_node_id
LEFT JOIN proxy_nodes p ON p.id = d.proxy_node_id
LEFT JOIN users u ON u.id = d.owner_user_id
ORDER BY d.id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DNSEntry
	for rows.Next() {
		var item DNSEntry
		var lbNodeID sql.NullInt64
		var proxyNodeID sql.NullInt64
		var ownerUserID sql.NullInt64
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Hostname,
			&lbNodeID,
			&item.LBNodeName,
			&proxyNodeID,
			&item.ProxyNodeName,
			&ownerUserID,
			&item.OwnerUsername,
			&item.OwnerRole,
			&item.Note,
			&item.Weight,
			&item.State,
			&cooldown,
			&lastOK,
			&item.FailCount,
		); err != nil {
			return nil, err
		}
		if lbNodeID.Valid {
			v := lbNodeID.Int64
			item.LBNodeID = &v
		}
		if proxyNodeID.Valid {
			v := proxyNodeID.Int64
			item.ProxyNodeID = &v
		}
		if ownerUserID.Valid {
			v := ownerUserID.Int64
			item.OwnerUserID = &v
		}
		if cooldown.Valid {
			t := cooldown.Time
			item.CooldownUntil = &t
		}
		if lastOK.Valid {
			t := lastOK.Time
			item.LastOKAt = &t
		}
		normalizeDNSEntryHostname(&item)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetDNSEntryByID(ctx context.Context, id int64) (DNSEntry, error) {
	if id <= 0 {
		return DNSEntry{}, fmt.Errorf("invalid dns entry id")
	}
	var item DNSEntry
	var lbNodeID sql.NullInt64
	var proxyNodeID sql.NullInt64
	var ownerUserID sql.NullInt64
	var cooldown sql.NullTime
	var lastOK sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT d.id, d.hostname, d.lb_node_id, COALESCE(n.name, ''), d.proxy_node_id, COALESCE(p.name, ''), d.owner_user_id, COALESCE(u.username, ''), COALESCE(u.role, ''), COALESCE(d.note, ''), d.weight, d.state, d.cooldown_until, d.last_ok_at, d.fail_count
FROM dns_entries d
LEFT JOIN lb_nodes n ON n.id = d.lb_node_id
LEFT JOIN proxy_nodes p ON p.id = d.proxy_node_id
LEFT JOIN users u ON u.id = d.owner_user_id
WHERE d.id = $1
`, id).Scan(
		&item.ID,
		&item.Hostname,
		&lbNodeID,
		&item.LBNodeName,
		&proxyNodeID,
		&item.ProxyNodeName,
		&ownerUserID,
		&item.OwnerUsername,
		&item.OwnerRole,
		&item.Note,
		&item.Weight,
		&item.State,
		&cooldown,
		&lastOK,
		&item.FailCount,
	)
	if err != nil {
		return DNSEntry{}, err
	}
	if lbNodeID.Valid {
		v := lbNodeID.Int64
		item.LBNodeID = &v
	}
	if proxyNodeID.Valid {
		v := proxyNodeID.Int64
		item.ProxyNodeID = &v
	}
	if ownerUserID.Valid {
		v := ownerUserID.Int64
		item.OwnerUserID = &v
	}
	if cooldown.Valid {
		t := cooldown.Time
		item.CooldownUntil = &t
	}
	if lastOK.Valid {
		t := lastOK.Time
		item.LastOKAt = &t
	}
	normalizeDNSEntryHostname(&item)
	return item, nil
}

func (r *Repository) CreateDNSEntry(ctx context.Context, in UpsertDNSEntryInput) (DNSEntry, error) {
	in.Hostname = NormalizeDNSHostname(in.Hostname)
	if in.Hostname == "" {
		return DNSEntry{}, fmt.Errorf("hostname is required")
	}
	if in.Weight <= 0 {
		in.Weight = 1
	}
	if strings.TrimSpace(in.State) == "" {
		in.State = "ACTIVE"
	}

	var out DNSEntry
	err := r.db.QueryRowContext(ctx, `
INSERT INTO dns_entries (hostname, lb_node_id, proxy_node_id, owner_user_id, weight, state, cooldown_until, note)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id
`,
		in.Hostname, in.LBNodeID, in.ProxyNodeID, in.OwnerUserID, in.Weight, in.State, in.CooldownUntil, normalizeDNSNote(in.Note),
	).Scan(
		&out.ID,
	)
	if err != nil {
		return DNSEntry{}, err
	}
	return r.GetDNSEntryByID(ctx, out.ID)
}

func (r *Repository) UpdateDNSEntry(ctx context.Context, id int64, in UpsertDNSEntryInput) error {
	if strings.TrimSpace(in.Hostname) != "" {
		in.Hostname = NormalizeDNSHostname(in.Hostname)
		if in.Hostname == "" {
			return fmt.Errorf("hostname is required")
		}
	}
	if in.Weight <= 0 {
		in.Weight = 1
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE dns_entries
SET
    hostname = COALESCE(NULLIF($2, ''), hostname),
    lb_node_id = COALESCE($3, lb_node_id),
    proxy_node_id = COALESCE($4, proxy_node_id),
    weight = COALESCE($5, weight),
    state = COALESCE(NULLIF($6, ''), state),
    cooldown_until = $7,
    owner_user_id = CASE WHEN $9 THEN $8 ELSE owner_user_id END,
    note = CASE WHEN $10 THEN $11 ELSE note END
WHERE id = $1
`, id, in.Hostname, in.LBNodeID, in.ProxyNodeID, in.Weight, in.State, in.CooldownUntil, in.OwnerUserID, in.OwnerUserIDSet, in.NoteSet, normalizeDNSNote(in.Note))
	return err
}

func normalizeDNSNote(raw string) string {
	note := strings.TrimSpace(raw)
	runes := []rune(note)
	if len(runes) > 80 {
		note = string(runes[:80])
	}
	return note
}

func (r *Repository) SetDNSEntryNote(ctx context.Context, id int64, note string) error {
	if id <= 0 {
		return fmt.Errorf("invalid dns entry id")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE dns_entries
SET note = $2
WHERE id = $1
`, id, normalizeDNSNote(note))
	return err
}

func (r *Repository) DeleteDNSEntry(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM dns_entries WHERE id = $1`, id)
	return err
}

func (r *Repository) ClearDNSEntryLBNode(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid dns entry id")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE dns_entries
SET lb_node_id = NULL
WHERE id = $1
`, id)
	return err
}

func (r *Repository) SetDNSEntryState(ctx context.Context, id int64, state string) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE dns_entries
SET state = UPPER($2)
WHERE id = $1
`, id, state)
	return err
}

func (r *Repository) ActivateDNSEntryUnique(ctx context.Context, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var lbScope sql.NullInt64
	var proxyScope sql.NullInt64
	var ownerScope sql.NullInt64
	err = tx.QueryRowContext(ctx, `
SELECT lb_node_id, proxy_node_id, owner_user_id
FROM dns_entries
WHERE id = $1
`, id).Scan(&lbScope, &proxyScope, &ownerScope)
	if err != nil {
		return err
	}
	lbID := int64(0)
	if lbScope.Valid {
		lbID = lbScope.Int64
	}
	proxyID := int64(0)
	if proxyScope.Valid {
		proxyID = proxyScope.Int64
	}
	ownerID := int64(0)
	if ownerScope.Valid {
		ownerID = ownerScope.Int64
	}
	if proxyID > 0 {
		if _, err := tx.ExecContext(ctx, `
UPDATE dns_entries
SET state = 'DISABLED'
WHERE proxy_node_id = $1
  AND id <> $3
  AND state = 'ACTIVE'
  AND ((owner_user_id IS NULL AND $2 = 0) OR owner_user_id = $2)
`, proxyID, ownerID, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
UPDATE dns_entries
SET state = 'DISABLED'
WHERE COALESCE(lb_node_id, 0) = $1
  AND proxy_node_id IS NULL
  AND id <> $3
  AND state = 'ACTIVE'
  AND ((owner_user_id IS NULL AND $2 = 0) OR owner_user_id = $2)
`, lbID, ownerID, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE dns_entries
SET state = 'ACTIVE'
WHERE id = $1
`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) RotateNextProxyDNSEntry(ctx context.Context, proxyNodeID int64) (DNSEntry, *DNSEntry, error) {
	if proxyNodeID <= 0 {
		return DNSEntry{}, nil, fmt.Errorf("invalid proxy node id")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return DNSEntry{}, nil, err
	}
	defer tx.Rollback()

	var current *DNSEntry
	{
		row := tx.QueryRowContext(ctx, `
SELECT id, hostname, proxy_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE proxy_node_id = $1
  AND state = 'ACTIVE'
ORDER BY id ASC
LIMIT 1
`, proxyNodeID)
		item := DNSEntry{}
		var proxyID sql.NullInt64
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		switch err := row.Scan(&item.ID, &item.Hostname, &proxyID, &item.Weight, &item.State, &cooldown, &lastOK, &item.FailCount); err {
		case nil:
			if proxyID.Valid {
				v := proxyID.Int64
				item.ProxyNodeID = &v
			}
			if cooldown.Valid {
				t := cooldown.Time
				item.CooldownUntil = &t
			}
			if lastOK.Valid {
				t := lastOK.Time
				item.LastOKAt = &t
			}
			normalizeDNSEntryHostname(&item)
			current = &item
		case sql.ErrNoRows:
		default:
			return DNSEntry{}, nil, err
		}
	}

	afterID := int64(0)
	if current != nil {
		afterID = current.ID
	}
	scan := func(row *sql.Row) (DNSEntry, error) {
		item := DNSEntry{}
		var proxyID sql.NullInt64
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		if err := row.Scan(&item.ID, &item.Hostname, &proxyID, &item.Weight, &item.State, &cooldown, &lastOK, &item.FailCount); err != nil {
			return DNSEntry{}, err
		}
		if proxyID.Valid {
			v := proxyID.Int64
			item.ProxyNodeID = &v
		}
		if cooldown.Valid {
			t := cooldown.Time
			item.CooldownUntil = &t
		}
		if lastOK.Valid {
			t := lastOK.Time
			item.LastOKAt = &t
		}
		normalizeDNSEntryHostname(&item)
		return item, nil
	}
	next, err := scan(tx.QueryRowContext(ctx, `
SELECT id, hostname, proxy_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE proxy_node_id = $1
  AND id > $2
ORDER BY id ASC
LIMIT 1
`, proxyNodeID, afterID))
	if err == sql.ErrNoRows {
		next, err = scan(tx.QueryRowContext(ctx, `
SELECT id, hostname, proxy_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE proxy_node_id = $1
ORDER BY id ASC
LIMIT 1
`, proxyNodeID))
	}
	if err != nil {
		return DNSEntry{}, nil, fmt.Errorf("no dns entries available for selected proxy")
	}
	if current != nil && current.ID != next.ID {
		if _, err := tx.ExecContext(ctx, `UPDATE dns_entries SET state = 'DISABLED' WHERE id = $1`, current.ID); err != nil {
			return DNSEntry{}, nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dns_entries SET state = 'ACTIVE' WHERE id = $1`, next.ID); err != nil {
		return DNSEntry{}, nil, err
	}
	next.State = "ACTIVE"
	if current != nil && current.ID != next.ID {
		current.State = "DISABLED"
	}
	if err := tx.Commit(); err != nil {
		return DNSEntry{}, nil, err
	}
	return next, current, nil
}

func (r *Repository) RotateNextDNSEntry(ctx context.Context, lbNodeID *int64, ownerUserID *int64) (DNSEntry, *DNSEntry, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return DNSEntry{}, nil, err
	}
	defer tx.Rollback()

	scope := int64(0)
	if lbNodeID != nil {
		scope = *lbNodeID
	}
	ownerScope := int64(0)
	if ownerUserID != nil {
		ownerScope = *ownerUserID
	}

	var current *DNSEntry
	{
		row := tx.QueryRowContext(ctx, `
SELECT id, hostname, lb_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE COALESCE(lb_node_id, 0) = $1
  AND proxy_node_id IS NULL
  AND ((owner_user_id IS NULL AND $2 = 0) OR owner_user_id = $2)
  AND state = 'ACTIVE'
ORDER BY id ASC
LIMIT 1
`, scope, ownerScope)
		item := DNSEntry{}
		var lb sql.NullInt64
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		switch err := row.Scan(
			&item.ID,
			&item.Hostname,
			&lb,
			&item.Weight,
			&item.State,
			&cooldown,
			&lastOK,
			&item.FailCount,
		); err {
		case nil:
			if lb.Valid {
				v := lb.Int64
				item.LBNodeID = &v
			}
			if cooldown.Valid {
				t := cooldown.Time
				item.CooldownUntil = &t
			}
			if lastOK.Valid {
				t := lastOK.Time
				item.LastOKAt = &t
			}
			normalizeDNSEntryHostname(&item)
			current = &item
		case sql.ErrNoRows:
		default:
			return DNSEntry{}, nil, err
		}
	}

	afterID := int64(0)
	if current != nil {
		afterID = current.ID
	}

	scanEntry := func(row *sql.Row) (DNSEntry, error) {
		item := DNSEntry{}
		var lb sql.NullInt64
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		if err := row.Scan(
			&item.ID,
			&item.Hostname,
			&lb,
			&item.Weight,
			&item.State,
			&cooldown,
			&lastOK,
			&item.FailCount,
		); err != nil {
			return DNSEntry{}, err
		}
		if lb.Valid {
			v := lb.Int64
			item.LBNodeID = &v
		}
		if cooldown.Valid {
			t := cooldown.Time
			item.CooldownUntil = &t
		}
		if lastOK.Valid {
			t := lastOK.Time
			item.LastOKAt = &t
		}
		normalizeDNSEntryHostname(&item)
		return item, nil
	}

	next, err := scanEntry(tx.QueryRowContext(ctx, `
SELECT id, hostname, lb_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE COALESCE(lb_node_id, 0) = $1
  AND proxy_node_id IS NULL
  AND ((owner_user_id IS NULL AND $3 = 0) OR owner_user_id = $3)
  AND id > $2
ORDER BY id ASC
LIMIT 1
`, scope, afterID, ownerScope))
	if err == sql.ErrNoRows {
		next, err = scanEntry(tx.QueryRowContext(ctx, `
SELECT id, hostname, lb_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
WHERE COALESCE(lb_node_id, 0) = $1
  AND proxy_node_id IS NULL
  AND ((owner_user_id IS NULL AND $2 = 0) OR owner_user_id = $2)
ORDER BY id ASC
LIMIT 1
`, scope, ownerScope))
	}
	if err != nil {
		return DNSEntry{}, nil, fmt.Errorf("no dns entries available for selected node")
	}

	if current != nil && current.ID != next.ID {
		if _, err := tx.ExecContext(ctx, `
UPDATE dns_entries
SET state = 'DISABLED'
WHERE id = $1
`, current.ID); err != nil {
			return DNSEntry{}, nil, err
		}
	}

	if _, err := tx.ExecContext(ctx, `
UPDATE dns_entries
SET state = 'ACTIVE'
WHERE id = $1
`, next.ID); err != nil {
		return DNSEntry{}, nil, err
	}
	next.State = "ACTIVE"
	if current != nil && current.ID != next.ID {
		current.State = "DISABLED"
	}
	if err := tx.Commit(); err != nil {
		return DNSEntry{}, nil, err
	}
	if current != nil && current.ID == next.ID {
		return next, current, nil
	}
	return next, current, nil
}

func (r *Repository) ListDNSRotateSettings(ctx context.Context) ([]DNSRotateSetting, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT node_scope, enabled, interval_minutes, last_rotated_at, updated_at
FROM dns_rotate_settings
ORDER BY node_scope ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]DNSRotateSetting, 0)
	for rows.Next() {
		var item DNSRotateSetting
		var last sql.NullTime
		if err := rows.Scan(&item.NodeScope, &item.Enabled, &item.IntervalMinutes, &last, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if last.Valid {
			t := last.Time
			item.LastRotatedAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertDNSRotateSetting(ctx context.Context, nodeScope string, enabled bool, intervalMinutes int) error {
	if strings.TrimSpace(nodeScope) == "" {
		return fmt.Errorf("node_scope is required")
	}
	if intervalMinutes < 0 {
		intervalMinutes = 0
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO dns_rotate_settings (node_scope, enabled, interval_minutes, updated_at)
VALUES ($1, $2, $3, NOW())
ON CONFLICT (node_scope) DO UPDATE
SET enabled = EXCLUDED.enabled,
    interval_minutes = EXCLUDED.interval_minutes,
    updated_at = NOW()
`, strings.TrimSpace(nodeScope), enabled, intervalMinutes)
	return err
}

func (r *Repository) TouchDNSRotateSetting(ctx context.Context, nodeScope string, at time.Time) error {
	if strings.TrimSpace(nodeScope) == "" {
		return fmt.Errorf("node_scope is required")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO dns_rotate_settings (node_scope, enabled, interval_minutes, last_rotated_at, updated_at)
VALUES ($1, TRUE, 0, $2, NOW())
ON CONFLICT (node_scope) DO UPDATE
SET last_rotated_at = EXCLUDED.last_rotated_at,
    updated_at = NOW()
`, strings.TrimSpace(nodeScope), at.UTC())
	return err
}
