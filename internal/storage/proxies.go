package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

type ProxyNode struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Host            string `json:"host"`
	PublicIP        string `json:"public_ip,omitempty"`
	SSHPort         int    `json:"ssh_port"`
	Status          string `json:"status"`
	LastHeartbeatAt string `json:"last_heartbeat_at,omitempty"`
	Metadata        string `json:"metadata"`
	CreatedAt       string `json:"created_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

type UpsertProxyNodeInput struct {
	Name     string
	Host     string
	PublicIP string
	SSHPort  int
	Status   string
	Metadata string
}

func (r *Repository) ListProxyNodes(ctx context.Context) ([]ProxyNode, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, host, COALESCE(host(public_ip), ''), ssh_port, status, last_heartbeat_at, metadata::text, created_at, updated_at
FROM proxy_nodes
ORDER BY id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ProxyNode, 0)
	for rows.Next() {
		var item ProxyNode
		var lastHeartbeat sql.NullTime
		var createdAt sql.NullTime
		var updatedAt sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.Host,
			&item.PublicIP,
			&item.SSHPort,
			&item.Status,
			&lastHeartbeat,
			&item.Metadata,
			&createdAt,
			&updatedAt,
		); err != nil {
			return nil, err
		}
		if lastHeartbeat.Valid {
			item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		if createdAt.Valid {
			item.CreatedAt = createdAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		if updatedAt.Valid {
			item.UpdatedAt = updatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetProxyNodeByID(ctx context.Context, id int64) (ProxyNode, error) {
	if id <= 0 {
		return ProxyNode{}, fmt.Errorf("invalid proxy node id")
	}
	var item ProxyNode
	var lastHeartbeat sql.NullTime
	var createdAt sql.NullTime
	var updatedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, host, COALESCE(host(public_ip), ''), ssh_port, status, last_heartbeat_at, metadata::text, created_at, updated_at
FROM proxy_nodes
WHERE id = $1
`, id).Scan(
		&item.ID,
		&item.Name,
		&item.Host,
		&item.PublicIP,
		&item.SSHPort,
		&item.Status,
		&lastHeartbeat,
		&item.Metadata,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return ProxyNode{}, err
	}
	if lastHeartbeat.Valid {
		item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	if createdAt.Valid {
		item.CreatedAt = createdAt.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	if updatedAt.Valid {
		item.UpdatedAt = updatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	return item, nil
}

func (r *Repository) GetProxyNodeByName(ctx context.Context, name string) (ProxyNode, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return ProxyNode{}, fmt.Errorf("name is required")
	}
	var item ProxyNode
	var lastHeartbeat sql.NullTime
	var createdAt sql.NullTime
	var updatedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, host, COALESCE(host(public_ip), ''), ssh_port, status, last_heartbeat_at, metadata::text, created_at, updated_at
FROM proxy_nodes
WHERE name = $1
`, name).Scan(
		&item.ID,
		&item.Name,
		&item.Host,
		&item.PublicIP,
		&item.SSHPort,
		&item.Status,
		&lastHeartbeat,
		&item.Metadata,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return ProxyNode{}, err
	}
	if lastHeartbeat.Valid {
		item.LastHeartbeatAt = lastHeartbeat.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	if createdAt.Valid {
		item.CreatedAt = createdAt.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	if updatedAt.Valid {
		item.UpdatedAt = updatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
	}
	return item, nil
}

func (r *Repository) UpsertProxyNode(ctx context.Context, in UpsertProxyNodeInput) (ProxyNode, error) {
	name := strings.TrimSpace(in.Name)
	host := strings.TrimSpace(in.Host)
	if name == "" || host == "" {
		return ProxyNode{}, fmt.Errorf("name and host are required")
	}
	if in.SSHPort <= 0 || in.SSHPort > 65535 {
		in.SSHPort = 22
	}
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if status == "" {
		status = "OFFLINE"
	}
	metadata := strings.TrimSpace(in.Metadata)
	if metadata == "" {
		metadata = "{}"
	}
	var id int64
	err := r.db.QueryRowContext(ctx, `
INSERT INTO proxy_nodes(name, host, public_ip, ssh_port, status, metadata, updated_at)
VALUES ($1, $2, NULLIF($3, '')::inet, $4, $5, $6::jsonb, NOW())
ON CONFLICT (name) DO UPDATE
SET host = EXCLUDED.host,
    public_ip = EXCLUDED.public_ip,
    ssh_port = EXCLUDED.ssh_port,
    status = EXCLUDED.status,
    metadata = COALESCE(proxy_nodes.metadata, '{}'::jsonb) || EXCLUDED.metadata,
    updated_at = NOW()
RETURNING id
`, name, host, strings.TrimSpace(in.PublicIP), in.SSHPort, status, metadata).Scan(&id)
	if err != nil {
		return ProxyNode{}, err
	}
	return r.GetProxyNodeByID(ctx, id)
}

func (r *Repository) UpdateProxyNode(ctx context.Context, id int64, in UpsertProxyNodeInput) error {
	if id <= 0 {
		return fmt.Errorf("invalid proxy node id")
	}
	name := strings.TrimSpace(in.Name)
	host := strings.TrimSpace(in.Host)
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if in.SSHPort <= 0 || in.SSHPort > 65535 {
		in.SSHPort = 22
	}
	metadata := strings.TrimSpace(in.Metadata)
	if metadata == "" {
		metadata = "{}"
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE proxy_nodes
SET name = COALESCE(NULLIF($2, ''), name),
    host = COALESCE(NULLIF($3, ''), host),
    public_ip = COALESCE(NULLIF($4, '')::inet, public_ip),
    ssh_port = COALESCE($5, ssh_port),
    status = COALESCE(NULLIF($6, ''), status),
    metadata = COALESCE(metadata, '{}'::jsonb) || $7::jsonb,
    updated_at = NOW()
WHERE id = $1
`, id, name, host, strings.TrimSpace(in.PublicIP), in.SSHPort, status, metadata)
	return err
}

func (r *Repository) SetProxyNodeSSHPortByName(ctx context.Context, name string, sshPort int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if sshPort <= 0 || sshPort > 65535 {
		return fmt.Errorf("invalid ssh port")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE proxy_nodes
SET ssh_port = $2,
    updated_at = NOW()
WHERE name = $1
`, name, sshPort)
	return err
}

func (r *Repository) DeleteProxyNodeByID(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid proxy node id")
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM proxy_nodes WHERE id = $1`, id)
	return err
}

func (r *Repository) MergeProxyNodeMetadataByID(ctx context.Context, id int64, patch map[string]any) error {
	if id <= 0 {
		return fmt.Errorf("invalid proxy node id")
	}
	if len(patch) == 0 {
		return nil
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("marshal proxy metadata patch: %w", err)
	}
	_, err = r.db.ExecContext(ctx, `
UPDATE proxy_nodes
SET metadata = COALESCE(metadata, '{}'::jsonb) || $2::jsonb,
    updated_at = NOW()
WHERE id = $1
`, id, string(b))
	return err
}
