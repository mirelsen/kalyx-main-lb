package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type AuditLogEntry struct {
	ID          int64          `json:"id"`
	ActorUserID *int64         `json:"actor_user_id,omitempty"`
	Action      string         `json:"action"`
	TargetType  string         `json:"target_type,omitempty"`
	TargetID    string         `json:"target_id,omitempty"`
	IP          string         `json:"ip,omitempty"`
	UserAgent   string         `json:"user_agent,omitempty"`
	CreatedAt   string         `json:"created_at"`
	Metadata    map[string]any `json:"metadata"`
}

func (r *Repository) InsertAuditEvent(
	ctx context.Context,
	actorUserID *int64,
	action, targetType, targetID, ip, userAgent string,
	metadata map[string]any,
) error {
	if metadata == nil {
		metadata = map[string]any{}
	}
	rawMeta, err := json.Marshal(metadata)
	if err != nil {
		rawMeta = []byte(`{}`)
	}
	var actor any = nil
	if actorUserID != nil {
		actor = *actorUserID
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO audit_logs (actor_user_id, action, target_type, target_id, ip, user_agent, metadata)
VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, '')::inet, $6, $7::jsonb)
`, actor, strings.TrimSpace(action), strings.TrimSpace(targetType), strings.TrimSpace(targetID), strings.TrimSpace(ip), userAgent, string(rawMeta))
	return err
}

func (r *Repository) ListAuditLogsByActionPrefix(ctx context.Context, actionPrefix string, limit int) ([]AuditLogEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, actor_user_id, action, target_type, target_id, ip::text, user_agent, created_at, metadata
FROM audit_logs
WHERE action LIKE $1
ORDER BY id DESC
LIMIT $2
`, strings.TrimSpace(actionPrefix)+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditLogEntry, 0, limit)
	for rows.Next() {
		var (
			item       AuditLogEntry
			actorID    sql.NullInt64
			targetType sql.NullString
			targetID   sql.NullString
			ip         sql.NullString
			userAgent  sql.NullString
			createdAt  time.Time
			metaRaw    []byte
		)
		if err := rows.Scan(&item.ID, &actorID, &item.Action, &targetType, &targetID, &ip, &userAgent, &createdAt, &metaRaw); err != nil {
			return nil, err
		}
		if actorID.Valid {
			v := actorID.Int64
			item.ActorUserID = &v
		}
		if targetType.Valid {
			item.TargetType = targetType.String
		}
		if targetID.Valid {
			item.TargetID = targetID.String
		}
		if ip.Valid {
			item.IP = ip.String
		}
		if userAgent.Valid {
			item.UserAgent = userAgent.String
		}
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		item.Metadata = map[string]any{}
		if len(metaRaw) > 0 {
			_ = json.Unmarshal(metaRaw, &item.Metadata)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) DeleteAuditLogsByActionPrefix(ctx context.Context, actionPrefix string) (int64, error) {
	prefix := strings.TrimSpace(actionPrefix)
	if prefix == "" {
		return 0, fmt.Errorf("action prefix is required")
	}
	res, err := r.db.ExecContext(ctx, `
DELETE FROM audit_logs
WHERE action LIKE $1
`, prefix+"%")
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

func (r *Repository) DeleteAuditLogsOlderThanDays(ctx context.Context, days int) (int64, error) {
	if days < 1 {
		days = 1
	}
	res, err := r.db.ExecContext(ctx, `
DELETE FROM audit_logs
WHERE created_at < NOW() - make_interval(days => $1)
`, days)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

func (r *Repository) DeleteAuditLogsByActionPrefixOlderThanDays(ctx context.Context, actionPrefix string, days int) (int64, error) {
	prefix := strings.TrimSpace(actionPrefix)
	if prefix == "" {
		return 0, fmt.Errorf("action prefix is required")
	}
	if days < 1 {
		days = 1
	}
	res, err := r.db.ExecContext(ctx, `
DELETE FROM audit_logs
WHERE action LIKE $1
  AND created_at < NOW() - make_interval(days => $2)
`, prefix+"%", days)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}
