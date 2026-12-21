package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type SecurityRule struct {
	ID            int64     `json:"id"`
	RuleType      string    `json:"rule_type"`
	Action        string    `json:"action"`
	Target        string    `json:"target"`
	Value         string    `json:"value"`
	Scope         string    `json:"scope"`
	Threshold     int       `json:"threshold"`
	WindowSeconds int       `json:"window_seconds"`
	BanSeconds    int       `json:"ban_seconds"`
	Enabled       bool      `json:"enabled"`
	Position      int       `json:"position"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SecurityBan struct {
	ID           int64      `json:"id"`
	IP           string     `json:"ip"`
	Scope        string     `json:"scope"`
	Reason       string     `json:"reason"`
	Country      string     `json:"country"`
	ASN          *int64     `json:"asn,omitempty"`
	ISP          string     `json:"isp"`
	UserAgent    string     `json:"user_agent"`
	SourceRuleID *int64     `json:"source_rule_id,omitempty"`
	ExpiresAt    time.Time  `json:"expires_at"`
	Active       bool       `json:"active"`
	Status       string     `json:"status,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	LiftedAt     *time.Time `json:"lifted_at,omitempty"`
}

type SecurityLog struct {
	ID        int64           `json:"id"`
	Decision  string          `json:"decision"`
	Reason    string          `json:"reason"`
	IP        string          `json:"ip"`
	Country   string          `json:"country"`
	ASN       *int64          `json:"asn,omitempty"`
	ISP       string          `json:"isp"`
	UserAgent string          `json:"user_agent"`
	Path      string          `json:"path"`
	Method    string          `json:"method"`
	RuleType  string          `json:"rule_type"`
	RuleID    *int64          `json:"rule_id,omitempty"`
	Metadata  json.RawMessage `json:"metadata"`
	CreatedAt time.Time       `json:"created_at"`
}

func (r *Repository) ListSecurityRules(ctx context.Context) ([]SecurityRule, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, rule_type, action, target, value, scope, threshold, window_seconds, ban_seconds, enabled, position, created_at, updated_at
FROM security_rules
ORDER BY rule_type ASC, position ASC, id ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SecurityRule, 0)
	for rows.Next() {
		var it SecurityRule
		if err := rows.Scan(
			&it.ID,
			&it.RuleType,
			&it.Action,
			&it.Target,
			&it.Value,
			&it.Scope,
			&it.Threshold,
			&it.WindowSeconds,
			&it.BanSeconds,
			&it.Enabled,
			&it.Position,
			&it.CreatedAt,
			&it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (r *Repository) ReplaceSecurityRules(ctx context.Context, rules []SecurityRule) error {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM security_rules WHERE rule_type <> 'ip_whitelist'`); err != nil {
		_ = tx.Rollback()
		return err
	}
	for idx, it := range rules {
		ruleType := strings.ToLower(strings.TrimSpace(it.RuleType))
		if ruleType == "ip_whitelist" {
			continue
		}
		action := strings.ToLower(strings.TrimSpace(it.Action))
		value := strings.TrimSpace(it.Value)
		scope := strings.TrimSpace(it.Scope)
		if scope == "" {
			scope = "global"
		}
		target := strings.ToLower(strings.TrimSpace(it.Target))
		if target == "" {
			target = "both"
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO security_rules (
    rule_type, action, target, value, scope, threshold, window_seconds, ban_seconds, enabled, position, created_at, updated_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW(),NOW())
`, ruleType, action, target, value, scope, it.Threshold, it.WindowSeconds, it.BanSeconds, it.Enabled, idx); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ListIPWhitelist(ctx context.Context) ([]SecurityRule, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, rule_type, action, target, value, scope, threshold, window_seconds, ban_seconds, enabled, position, created_at, updated_at
FROM security_rules
WHERE rule_type = 'ip_whitelist' AND action = 'allow' AND enabled = TRUE
ORDER BY created_at ASC, id ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]SecurityRule, 0)
	for rows.Next() {
		var it SecurityRule
		if err := rows.Scan(
			&it.ID, &it.RuleType, &it.Action, &it.Target, &it.Value, &it.Scope,
			&it.Threshold, &it.WindowSeconds, &it.BanSeconds, &it.Enabled, &it.Position,
			&it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func (r *Repository) AddIPWhitelist(ctx context.Context, ips []string) ([]string, error) {
	added := make([]string, 0, len(ips))
	for _, raw := range ips {
		ip := strings.TrimSpace(raw)
		if ip == "" {
			continue
		}
		res, err := r.db.ExecContext(ctx, `
INSERT INTO security_rules (
    rule_type, action, target, value, scope, threshold, window_seconds, ban_seconds, enabled, position, created_at, updated_at
)
SELECT 'ip_whitelist', 'allow', 'both', $1, 'global', 0, 0, 0, TRUE,
       COALESCE((SELECT MAX(position) + 1 FROM security_rules), 0), NOW(), NOW()
WHERE NOT EXISTS (
    SELECT 1 FROM security_rules WHERE rule_type = 'ip_whitelist' AND value = $1
)
`, ip)
		if err != nil {
			return added, err
		}
		n, _ := res.RowsAffected()
		if n > 0 {
			added = append(added, ip)
		}
	}
	return added, nil
}

func (r *Repository) DeleteIPWhitelist(ctx context.Context, ip string) error {
	_, err := r.db.ExecContext(ctx, `
DELETE FROM security_rules
WHERE rule_type = 'ip_whitelist' AND value = $1
`, strings.TrimSpace(ip))
	return err
}

func (r *Repository) LiftActiveSecurityBansByIP(ctx context.Context, ip string) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE security_bans
SET active = FALSE, lifted_at = NOW()
WHERE ip = $1 AND active = TRUE AND lifted_at IS NULL
`, strings.TrimSpace(ip))
	return err
}

func (r *Repository) InsertSecurityBan(ctx context.Context, in SecurityBan) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `
INSERT INTO security_bans (
    ip, scope, reason, country, asn, isp, user_agent, source_rule_id, expires_at, active, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,TRUE,NOW())
RETURNING id
`, strings.TrimSpace(in.IP), strings.TrimSpace(in.Scope), strings.TrimSpace(in.Reason), strings.TrimSpace(in.Country), in.ASN, strings.TrimSpace(in.ISP), strings.TrimSpace(in.UserAgent), in.SourceRuleID, in.ExpiresAt).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func securityBanStatus(it SecurityBan, now time.Time) string {
	if it.LiftedAt != nil || !it.Active {
		return "lifted"
	}
	if it.ExpiresAt.After(now) {
		return "active"
	}
	return "expired"
}

func (r *Repository) ListRecentSecurityBans(ctx context.Context, limit int) ([]SecurityBan, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, ip, scope, reason, country, asn, isp, user_agent, source_rule_id, expires_at, active, created_at, lifted_at
FROM security_bans
ORDER BY created_at DESC
LIMIT $1
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SecurityBan, 0)
	for rows.Next() {
		var it SecurityBan
		var asn sql.NullInt64
		var sourceRuleID sql.NullInt64
		var liftedAt sql.NullTime
		if err := rows.Scan(
			&it.ID,
			&it.IP,
			&it.Scope,
			&it.Reason,
			&it.Country,
			&asn,
			&it.ISP,
			&it.UserAgent,
			&sourceRuleID,
			&it.ExpiresAt,
			&it.Active,
			&it.CreatedAt,
			&liftedAt,
		); err != nil {
			return nil, err
		}
		if asn.Valid {
			v := asn.Int64
			it.ASN = &v
		}
		if sourceRuleID.Valid {
			v := sourceRuleID.Int64
			it.SourceRuleID = &v
		}
		if liftedAt.Valid {
			v := liftedAt.Time
			it.LiftedAt = &v
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for i := range items {
		items[i].Status = securityBanStatus(items[i], now)
	}
	return items, nil
}

func (r *Repository) ListActiveSecurityBans(ctx context.Context, limit int) ([]SecurityBan, error) {
	items, err := r.ListRecentSecurityBans(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]SecurityBan, 0, len(items))
	for _, it := range items {
		if it.Status == "active" {
			out = append(out, it)
		}
	}
	return out, nil
}

func (r *Repository) GetSecurityBanByID(ctx context.Context, id int64) (*SecurityBan, error) {
	var it SecurityBan
	var asn sql.NullInt64
	var sourceRuleID sql.NullInt64
	var liftedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, ip, scope, reason, country, asn, isp, user_agent, source_rule_id, expires_at, active, created_at, lifted_at
FROM security_bans
WHERE id = $1
`, id).Scan(
		&it.ID,
		&it.IP,
		&it.Scope,
		&it.Reason,
		&it.Country,
		&asn,
		&it.ISP,
		&it.UserAgent,
		&sourceRuleID,
		&it.ExpiresAt,
		&it.Active,
		&it.CreatedAt,
		&liftedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if asn.Valid {
		v := asn.Int64
		it.ASN = &v
	}
	if sourceRuleID.Valid {
		v := sourceRuleID.Int64
		it.SourceRuleID = &v
	}
	if liftedAt.Valid {
		v := liftedAt.Time
		it.LiftedAt = &v
	}
	return &it, nil
}

func (r *Repository) GetActiveSecurityBanByIP(ctx context.Context, ip string) (*SecurityBan, error) {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return nil, nil
	}
	var it SecurityBan
	var asn sql.NullInt64
	var sourceRuleID sql.NullInt64
	var liftedAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, ip, scope, reason, country, asn, isp, user_agent, source_rule_id, expires_at, active, created_at, lifted_at
FROM security_bans
WHERE active = TRUE AND expires_at > NOW() AND ip = $1
ORDER BY created_at DESC
LIMIT 1
`, ip).Scan(
		&it.ID,
		&it.IP,
		&it.Scope,
		&it.Reason,
		&it.Country,
		&asn,
		&it.ISP,
		&it.UserAgent,
		&sourceRuleID,
		&it.ExpiresAt,
		&it.Active,
		&it.CreatedAt,
		&liftedAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if asn.Valid {
		v := asn.Int64
		it.ASN = &v
	}
	if sourceRuleID.Valid {
		v := sourceRuleID.Int64
		it.SourceRuleID = &v
	}
	if liftedAt.Valid {
		v := liftedAt.Time
		it.LiftedAt = &v
	}
	return &it, nil
}

func (r *Repository) DeactivateSecurityBan(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE security_bans
SET active = FALSE,
    lifted_at = NOW()
WHERE id = $1
`, id)
	return err
}

func (r *Repository) ListSecurityLogs(ctx context.Context, limit int) ([]SecurityLog, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 5000 {
		limit = 5000
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, decision, reason, ip, country, asn, isp, user_agent, path, method, rule_type, rule_id, metadata, created_at
FROM security_logs
ORDER BY created_at DESC
LIMIT $1
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]SecurityLog, 0, limit)
	for rows.Next() {
		var it SecurityLog
		var asn sql.NullInt64
		var ruleID sql.NullInt64
		if err := rows.Scan(
			&it.ID,
			&it.Decision,
			&it.Reason,
			&it.IP,
			&it.Country,
			&asn,
			&it.ISP,
			&it.UserAgent,
			&it.Path,
			&it.Method,
			&it.RuleType,
			&ruleID,
			&it.Metadata,
			&it.CreatedAt,
		); err != nil {
			return nil, err
		}
		if asn.Valid {
			v := asn.Int64
			it.ASN = &v
		}
		if ruleID.Valid {
			v := ruleID.Int64
			it.RuleID = &v
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) InsertSecurityLog(ctx context.Context, in SecurityLog) error {
	meta := strings.TrimSpace(string(in.Metadata))
	if meta == "" {
		meta = "{}"
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO security_logs (
    decision, reason, ip, country, asn, isp, user_agent, path, method, rule_type, rule_id, metadata, created_at
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,NOW())
`, strings.TrimSpace(in.Decision), strings.TrimSpace(in.Reason), strings.TrimSpace(in.IP), strings.TrimSpace(in.Country), in.ASN, strings.TrimSpace(in.ISP), strings.TrimSpace(in.UserAgent), strings.TrimSpace(in.Path), strings.TrimSpace(in.Method), strings.TrimSpace(in.RuleType), in.RuleID, meta)
	return err
}
