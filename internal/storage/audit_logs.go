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

func likeContainsPattern(raw string) string {
	q := strings.TrimSpace(raw)
	if q == "" {
		return ""
	}
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return "%" + q + "%"
}

func (r *Repository) ListLineIDsByUsernameContains(ctx context.Context, username string, limit int) ([]int64, error) {
	pattern := likeContainsPattern(username)
	if pattern == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id
FROM lines
WHERE username ILIKE $1 ESCAPE '\'
ORDER BY id DESC
LIMIT $2
`, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0, 32)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (r *Repository) ListAuditLogsByActionPrefixPaged(ctx context.Context, actionPrefix, username string, beforeID int64, limit int) ([]AuditLogEntry, bool, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}
	prefix := strings.TrimSpace(actionPrefix) + "%"
	username = strings.TrimSpace(username)
	fetchLimit := limit + 1

	var (
		rows *sql.Rows
		err  error
	)
	if username == "" {
		rows, err = r.db.QueryContext(ctx, `
SELECT id, actor_user_id, action, target_type, target_id, ip::text, user_agent, created_at, metadata
FROM audit_logs
WHERE action LIKE $1
  AND ($2::bigint = 0 OR id < $2)
ORDER BY id DESC
LIMIT $3
`, prefix, beforeID, fetchLimit)
	} else {
		lineIDs, listErr := r.ListLineIDsByUsernameContains(ctx, username, 500)
		if listErr != nil {
			return nil, false, listErr
		}
		idTexts := make([]string, 0, len(lineIDs))
		for _, id := range lineIDs {
			if id > 0 {
				idTexts = append(idTexts, fmt.Sprintf("%d", id))
			}
		}
		pattern := likeContainsPattern(username)
		rows, err = r.db.QueryContext(ctx, `
SELECT id, actor_user_id, action, target_type, target_id, ip::text, user_agent, created_at, metadata
FROM audit_logs
WHERE action LIKE $1
  AND ($2::bigint = 0 OR id < $2)
  AND (
    (cardinality($3::text[]) > 0 AND (target_id = ANY($3::text[]) OR COALESCE(metadata->>'line_id','') = ANY($3::text[])))
    OR COALESCE(metadata->>'username','') ILIKE $4 ESCAPE '\'
  )
ORDER BY id DESC
LIMIT $5
`, prefix, beforeID, stringArray(idTexts), pattern, fetchLimit)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]AuditLogEntry, 0, fetchLimit)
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
			return nil, false, err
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
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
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
