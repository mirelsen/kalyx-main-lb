package storage

import (
	"context"
	"fmt"
)

type HeartbeatInput struct {
	Name          string `json:"name"`
	PublicIP      string `json:"public_ip"`
	Status        string `json:"status"`
	CapacityScore int    `json:"capacity_score"`
	Metadata      string `json:"metadata"`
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
INSERT INTO lb_nodes (name, public_ip, status, last_heartbeat_at, capacity_score, metadata)
VALUES ($1, NULLIF($2, '')::inet, $3, NOW(), $4, $5::jsonb)
ON CONFLICT (name) DO UPDATE
SET public_ip = EXCLUDED.public_ip,
    status = EXCLUDED.status,
    last_heartbeat_at = NOW(),
    capacity_score = EXCLUDED.capacity_score,
    metadata = EXCLUDED.metadata
`, in.Name, in.PublicIP, in.Status, in.CapacityScore, in.Metadata)
	if err != nil {
		return fmt.Errorf("upsert lb heartbeat: %w", err)
	}
	return nil
}
