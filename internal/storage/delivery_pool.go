package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type IPPoolEntry struct {
	ID            int64      `json:"id"`
	Label         string     `json:"label"`
	IP            string     `json:"ip"`
	Port          int        `json:"port"`
	LBNodeID      *int64     `json:"lb_node_id,omitempty"`
	Weight        int        `json:"weight"`
	State         string     `json:"state"`
	CooldownUntil *time.Time `json:"cooldown_until,omitempty"`
	Metadata      string     `json:"metadata"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type UpsertIPPoolInput struct {
	Label         string
	IP            string
	Port          int
	LBNodeID      *int64
	Weight        int
	State         string
	CooldownUntil *time.Time
	Metadata      string
}

type DeliveryTarget struct {
	Address string
	Weight  int
	LBID    string
}

func (r *Repository) ListIPPoolEntries(ctx context.Context) ([]IPPoolEntry, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, label, host(ip), port, lb_node_id, weight, state, cooldown_until, metadata::text, created_at, updated_at
FROM ip_pool_entries
ORDER BY id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []IPPoolEntry
	for rows.Next() {
		var item IPPoolEntry
		var lbNodeID sql.NullInt64
		var cooldown sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Label,
			&item.IP,
			&item.Port,
			&lbNodeID,
			&item.Weight,
			&item.State,
			&cooldown,
			&item.Metadata,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if lbNodeID.Valid {
			v := lbNodeID.Int64
			item.LBNodeID = &v
		}
		if cooldown.Valid {
			t := cooldown.Time
			item.CooldownUntil = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) CreateIPPoolEntry(ctx context.Context, in UpsertIPPoolInput) (IPPoolEntry, error) {
	if strings.TrimSpace(in.Label) == "" || strings.TrimSpace(in.IP) == "" {
		return IPPoolEntry{}, fmt.Errorf("label and ip are required")
	}
	if in.Port <= 0 {
		in.Port = 80
	}
	if in.Weight <= 0 {
		in.Weight = 1
	}
	if in.State == "" {
		in.State = "ACTIVE"
	}
	if in.Metadata == "" {
		in.Metadata = "{}"
	}

	var out IPPoolEntry
	var lbNodeID sql.NullInt64
	var cooldown sql.NullTime
	err := r.db.QueryRowContext(ctx, `
INSERT INTO ip_pool_entries (label, ip, port, lb_node_id, weight, state, cooldown_until, metadata)
VALUES ($1, NULLIF($2, '')::inet, $3, $4, $5, $6, $7, $8::jsonb)
RETURNING id, label, host(ip), port, lb_node_id, weight, state, cooldown_until, metadata::text, created_at, updated_at
`,
		in.Label, in.IP, in.Port, in.LBNodeID, in.Weight, in.State, in.CooldownUntil, in.Metadata,
	).Scan(
		&out.ID,
		&out.Label,
		&out.IP,
		&out.Port,
		&lbNodeID,
		&out.Weight,
		&out.State,
		&cooldown,
		&out.Metadata,
		&out.CreatedAt,
		&out.UpdatedAt,
	)
	if err != nil {
		return IPPoolEntry{}, err
	}
	if lbNodeID.Valid {
		v := lbNodeID.Int64
		out.LBNodeID = &v
	}
	if cooldown.Valid {
		t := cooldown.Time
		out.CooldownUntil = &t
	}
	return out, nil
}

func (r *Repository) UpdateIPPoolEntry(ctx context.Context, id int64, in UpsertIPPoolInput) error {
	if in.Weight <= 0 {
		in.Weight = 1
	}
	if in.Port <= 0 {
		in.Port = 80
	}
	if in.Metadata == "" {
		in.Metadata = "{}"
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE ip_pool_entries
SET
    label = COALESCE(NULLIF($2, ''), label),
    ip = COALESCE(NULLIF($3, '')::inet, ip),
    port = COALESCE($4, port),
    lb_node_id = COALESCE($5, lb_node_id),
    weight = COALESCE($6, weight),
    state = COALESCE(NULLIF($7, ''), state),
    cooldown_until = $8,
    metadata = COALESCE(NULLIF($9, '')::jsonb, metadata),
    updated_at = NOW()
WHERE id = $1
`, id, in.Label, in.IP, in.Port, in.LBNodeID, in.Weight, in.State, in.CooldownUntil, in.Metadata)
	return err
}

func (r *Repository) DeleteIPPoolEntry(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM ip_pool_entries WHERE id = $1`, id)
	return err
}

func (r *Repository) ListActiveDeliveryTargets(ctx context.Context) ([]DeliveryTarget, error) {
	var out []DeliveryTarget

	dnsRows, err := r.db.QueryContext(ctx, `
SELECT d.hostname, d.weight, n.name
FROM dns_entries d
JOIN lb_nodes n ON n.id = d.lb_node_id
WHERE d.state = 'ACTIVE' AND n.status = 'ONLINE'
`)
	if err == nil {
		defer dnsRows.Close()
		for dnsRows.Next() {
			var t DeliveryTarget
			if err := dnsRows.Scan(&t.Address, &t.Weight, &t.LBID); err == nil {
				out = append(out, t)
			}
		}
	}

	ipRows, err := r.db.QueryContext(ctx, `
SELECT host(ip), port, weight
FROM ip_pool_entries
WHERE state = 'ACTIVE'
`)
	if err == nil {
		defer ipRows.Close()
		for ipRows.Next() {
			var ip string
			var port int
			var weight int
			if err := ipRows.Scan(&ip, &port, &weight); err == nil {
				out = append(out, DeliveryTarget{
					Address: fmt.Sprintf("%s:%d", ip, port),
					Weight:  weight,
				})
			}
		}
	}

	if len(out) == 0 {
		out = append(out, DeliveryTarget{
			Address: "localhost",
			Weight:  1,
		})
	}
	return out, nil
}
