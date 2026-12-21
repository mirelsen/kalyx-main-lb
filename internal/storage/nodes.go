package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

type HeartbeatInput struct {
	LBNodeID      int64  `json:"lb_node_id"`
	Name          string `json:"name"`
	PublicIP      string `json:"public_ip"`
	Status        string `json:"status"`
	CapacityScore int    `json:"capacity_score"`
	Metadata      string `json:"metadata"`
}

type LBNode struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	PublicIP        string `json:"public_ip"`
	Status          string `json:"status"`
	LastHeartbeatAt string `json:"last_heartbeat_at,omitempty"`
	CapacityScore   int    `json:"capacity_score"`
	SSHPort         int    `json:"ssh_port"`
	Metadata        string `json:"metadata"`
}

func (r *Repository) UpsertLBHeartbeat(ctx context.Context, in HeartbeatInput) error {
	if in.Status == "" {
		in.Status = "ONLINE"
	}
	if in.CapacityScore < 0 {
		in.CapacityScore = 0
	}
	if in.Metadata == "" {
		in.Metadata = "{}"
	}
	_, err := r.db.ExecContext(ctx, `
WITH by_id AS (
	UPDATE lb_nodes
	SET public_ip = NULLIF($2, '')::inet,
	    status = $3,
	    last_heartbeat_at = NOW(),
	    capacity_score = $4,
	    metadata = COALESCE(lb_nodes.metadata, '{}'::jsonb) || $5::jsonb
	WHERE $6 > 0
	  AND id = $6
	RETURNING id
),
by_name AS (
	UPDATE lb_nodes
	SET public_ip = NULLIF($2, '')::inet,
	    status = $3,
	    last_heartbeat_at = NOW(),
	    capacity_score = $4,
	    metadata = COALESCE(lb_nodes.metadata, '{}'::jsonb) || $5::jsonb
	WHERE NOT EXISTS (SELECT 1 FROM by_id)
	  AND name = $1
	RETURNING id
),
by_ip AS (
	UPDATE lb_nodes
	SET status = $3,
	    last_heartbeat_at = NOW(),
	    capacity_score = $4,
	    metadata = COALESCE(lb_nodes.metadata, '{}'::jsonb) || $5::jsonb
	WHERE NOT EXISTS (SELECT 1 FROM by_name)
	  AND NULLIF($2, '') IS NOT NULL
	  AND public_ip = NULLIF($2, '')::inet
	RETURNING id
)
INSERT INTO lb_nodes (name, public_ip, status, last_heartbeat_at, capacity_score, metadata)
SELECT $1, NULLIF($2, '')::inet, $3, NOW(), $4, $5::jsonb
WHERE NOT EXISTS (SELECT 1 FROM by_id)
  AND NOT EXISTS (SELECT 1 FROM by_name)
  AND NOT EXISTS (SELECT 1 FROM by_ip)
`, in.Name, in.PublicIP, in.Status, in.CapacityScore, in.Metadata, in.LBNodeID)
	if err != nil {
		return fmt.Errorf("upsert lb heartbeat: %w", err)
	}
	return nil
}

func (r *Repository) ListLBNodes(ctx context.Context) ([]LBNode, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, host(public_ip), status, last_heartbeat_at, capacity_score, ssh_port, metadata::text
FROM lb_nodes
ORDER BY id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LBNode
	for rows.Next() {
		var item LBNode
		var lastHeartbeat sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.PublicIP,
			&item.Status,
			&lastHeartbeat,
			&item.CapacityScore,
			&item.SSHPort,
			&item.Metadata,
		); err != nil {
			return nil, err
		}
		if lastHeartbeat.Valid {
			item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetLBNodeByID(ctx context.Context, id int64) (LBNode, error) {
	if id <= 0 {
		return LBNode{}, fmt.Errorf("invalid lb node id")
	}
	var item LBNode
	var lastHeartbeat sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, host(public_ip), status, last_heartbeat_at, capacity_score, ssh_port, metadata::text
FROM lb_nodes
WHERE id = $1
`, id).Scan(
		&item.ID,
		&item.Name,
		&item.PublicIP,
		&item.Status,
		&lastHeartbeat,
		&item.CapacityScore,
		&item.SSHPort,
		&item.Metadata,
	)
	if err != nil {
		return LBNode{}, err
	}
	if lastHeartbeat.Valid {
		item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	return item, nil
}

func (r *Repository) GetLBNodeByName(ctx context.Context, name string) (LBNode, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return LBNode{}, fmt.Errorf("name is required")
	}
	var item LBNode
	var lastHeartbeat sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, host(public_ip), status, last_heartbeat_at, capacity_score, ssh_port, metadata::text
FROM lb_nodes
WHERE name = $1
`, name).Scan(
		&item.ID,
		&item.Name,
		&item.PublicIP,
		&item.Status,
		&lastHeartbeat,
		&item.CapacityScore,
		&item.SSHPort,
		&item.Metadata,
	)
	if err != nil {
		return LBNode{}, err
	}
	if lastHeartbeat.Valid {
		item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	return item, nil
}

func (r *Repository) SetLBNodeSSHPortByName(ctx context.Context, name string, sshPort int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if sshPort <= 0 || sshPort > 65535 {
		return fmt.Errorf("invalid ssh port")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lb_nodes
SET ssh_port = $2
WHERE name = $1
`, name, sshPort)
	if err != nil {
		return fmt.Errorf("set lb ssh port: %w", err)
	}
	return nil
}

func (r *Repository) SetLBNodeNameByID(ctx context.Context, id int64, name string) error {
	if id <= 0 {
		return fmt.Errorf("invalid lb node id")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("name is required")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lb_nodes
SET name = $2
WHERE id = $1
`, id, name)
	if err != nil {
		return fmt.Errorf("set lb name: %w", err)
	}
	return nil
}

func (r *Repository) SetLBNodePublicIPByID(ctx context.Context, id int64, publicIP string) error {
	if id <= 0 {
		return fmt.Errorf("invalid lb node id")
	}
	publicIP = strings.TrimSpace(publicIP)
	if publicIP == "" {
		return fmt.Errorf("public ip is required")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lb_nodes
SET public_ip = NULLIF($2, '')::inet
WHERE id = $1
`, id, publicIP)
	if err != nil {
		return fmt.Errorf("set lb public ip: %w", err)
	}
	return nil
}

func (r *Repository) DeleteLBNodeByID(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid lb node id")
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM lb_nodes WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete lb node: %w", err)
	}
	return nil
}

const MainDeliveryNodeName = "MAIN"

func (r *Repository) GetMainDeliveryNode(ctx context.Context) (LBNode, error) {
	var item LBNode
	var lastHeartbeat sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, host(public_ip), status, last_heartbeat_at, capacity_score, ssh_port, metadata::text
FROM lb_nodes
WHERE name = $1
   OR COALESCE(metadata->>'is_main_delivery', '') IN ('true', '1', 't')
ORDER BY CASE WHEN name = $1 THEN 0 ELSE 1 END, id ASC
LIMIT 1
`, MainDeliveryNodeName).Scan(
		&item.ID,
		&item.Name,
		&item.PublicIP,
		&item.Status,
		&lastHeartbeat,
		&item.CapacityScore,
		&item.SSHPort,
		&item.Metadata,
	)
	if err != nil {
		return LBNode{}, err
	}
	if lastHeartbeat.Valid {
		item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	return item, nil
}

func (r *Repository) EnsureMainDeliveryNode(ctx context.Context, publicIP, metadataJSON string) (LBNode, error) {
	publicIP = strings.TrimSpace(publicIP)
	if publicIP == "" {
		publicIP = "127.0.0.1"
	}
	if strings.TrimSpace(metadataJSON) == "" {
		metadataJSON = `{"is_main_delivery":true,"streams_on_demand":false}`
	}
	existing, err := r.GetMainDeliveryNode(ctx)
	if err == nil && existing.ID > 0 {
		if _, updErr := r.db.ExecContext(ctx, `
UPDATE lb_nodes
SET name = $2,
    public_ip = COALESCE(NULLIF($3, '')::inet, public_ip),
    metadata = COALESCE(metadata, '{}'::jsonb) || $4::jsonb
WHERE id = $1
`, existing.ID, MainDeliveryNodeName, publicIP, metadataJSON); updErr != nil {
			return LBNode{}, fmt.Errorf("update main delivery node: %w", updErr)
		}
		return r.GetLBNodeByID(ctx, existing.ID)
	}
	if _, insErr := r.db.ExecContext(ctx, `
INSERT INTO lb_nodes (name, public_ip, status, last_heartbeat_at, capacity_score, metadata)
VALUES ($1, $2::inet, 'OFFLINE', NOW(), 0, $3::jsonb)
ON CONFLICT (name) DO UPDATE
SET public_ip = EXCLUDED.public_ip,
    metadata = COALESCE(lb_nodes.metadata, '{}'::jsonb) || EXCLUDED.metadata
`, MainDeliveryNodeName, publicIP, metadataJSON); insErr != nil {
		return LBNode{}, fmt.Errorf("insert main delivery node: %w", insErr)
	}
	return r.GetLBNodeByName(ctx, MainDeliveryNodeName)
}

func (r *Repository) MergeLBNodeMetadataByID(ctx context.Context, id int64, patch map[string]any) error {
	if id <= 0 {
		return fmt.Errorf("invalid lb node id")
	}
	if len(patch) == 0 {
		return nil
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("marshal lb metadata patch: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
UPDATE lb_nodes
SET metadata = COALESCE(metadata, '{}'::jsonb) || $2::jsonb
WHERE id = $1
`, id, string(b))
	if err != nil {
		return fmt.Errorf("merge lb node metadata: %w", err)
	}
	return nil
}
