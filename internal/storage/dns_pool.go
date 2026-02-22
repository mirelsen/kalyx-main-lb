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
	LBNodeID      int64      `json:"lb_node_id"`
	Weight        int        `json:"weight"`
	State         string     `json:"state"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
	LastOKAt      *time.Time `json:"last_ok_at,omitempty"`
	FailCount     int        `json:"fail_count"`
}

type UpsertDNSEntryInput struct {
	Hostname      string
	LBNodeID      int64
	Weight        int
	State         string
	CooldownUntil *time.Time
}

func (r *Repository) ListDNSEntries(ctx context.Context) ([]DNSEntry, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, hostname, lb_node_id, weight, state, cooldown_until, last_ok_at, fail_count
FROM dns_entries
ORDER BY id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []DNSEntry
	for rows.Next() {
		var item DNSEntry
		var cooldown sql.NullTime
		var lastOK sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Hostname,
			&item.LBNodeID,
			&item.Weight,
			&item.State,
			&cooldown,
			&lastOK,
			&item.FailCount,
		); err != nil {
			return nil, err
		}
		if cooldown.Valid {
			t := cooldown.Time
			item.CooldownUntil = &t
		}
		if lastOK.Valid {
			t := lastOK.Time
			item.LastOKAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) CreateDNSEntry(ctx context.Context, in UpsertDNSEntryInput) (DNSEntry, error) {
	if strings.TrimSpace(in.Hostname) == "" {
		return DNSEntry{}, fmt.Errorf("hostname is required")
	}
	if in.LBNodeID <= 0 {
		return DNSEntry{}, fmt.Errorf("lb_node_id is required")
	}
	if in.Weight <= 0 {
		in.Weight = 1
	}
	if strings.TrimSpace(in.State) == "" {
		in.State = "ACTIVE"
	}

	var out DNSEntry
	var cooldown sql.NullTime
	var lastOK sql.NullTime
	err := r.db.QueryRowContext(ctx, `
INSERT INTO dns_entries (hostname, lb_node_id, weight, state, cooldown_until)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, hostname, lb_node_id, weight, state, cooldown_until, last_ok_at, fail_count
`,
		in.Hostname, in.LBNodeID, in.Weight, in.State, in.CooldownUntil,
	).Scan(
		&out.ID,
		&out.Hostname,
		&out.LBNodeID,
		&out.Weight,
		&out.State,
		&cooldown,
		&lastOK,
		&out.FailCount,
	)
	if err != nil {
		return DNSEntry{}, err
	}
	if cooldown.Valid {
		t := cooldown.Time
		out.CooldownUntil = &t
	}
	if lastOK.Valid {
		t := lastOK.Time
		out.LastOKAt = &t
	}
	return out, nil
}

func (r *Repository) UpdateDNSEntry(ctx context.Context, id int64, in UpsertDNSEntryInput) error {
	if in.Weight <= 0 {
		in.Weight = 1
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE dns_entries
SET
    hostname = COALESCE(NULLIF($2, ''), hostname),
    lb_node_id = COALESCE(NULLIF($3, 0), lb_node_id),
    weight = COALESCE($4, weight),
    state = COALESCE(NULLIF($5, ''), state),
    cooldown_until = $6
WHERE id = $1
`, id, in.Hostname, in.LBNodeID, in.Weight, in.State, in.CooldownUntil)
	return err
}
