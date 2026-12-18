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

var ErrCFAccountNotFound = errors.New("cloudflare account not found")

type CFSettings struct {
	Enabled             bool       `json:"enabled"`
	SyncIntervalMinutes int        `json:"sync_interval_minutes"`
	LastSyncAt          *time.Time `json:"last_sync_at,omitempty"`
	LastSyncStatus      string     `json:"last_sync_status"`
	LastSyncError       string     `json:"last_sync_error"`
}

type CFAccount struct {
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	TokenEnc       string          `json:"-"`
	TokenHint      string          `json:"token_hint"`
	CFAccountID    string          `json:"cf_account_id"`
	CFAccountName  string          `json:"cf_account_name"`
	Permissions    json.RawMessage `json:"permissions"`
	Status         string          `json:"status"`
	LastVerifiedAt *time.Time      `json:"last_verified_at,omitempty"`
	LastError      string          `json:"last_error"`
}

type CFAccountProbe struct {
	CFAccountID   string
	CFAccountName string
	Status        string
	LastError     string
	Permissions   []byte
	VerifiedAt    time.Time
}

type CFZone struct {
	ID                  int64      `json:"id"`
	AccountID           int64      `json:"account_id"`
	CFZoneID            string     `json:"cf_zone_id"`
	Name                string     `json:"name"`
	Status              string     `json:"status"`
	Paused              bool       `json:"paused"`
	ZoneType            string     `json:"zone_type"`
	PlanName            string     `json:"plan_name"`
	PlanLegacyID        string     `json:"plan_legacy_id"`
	NameServers         []string   `json:"nameservers"`
	OriginalNameServers []string   `json:"original_nameservers"`
	LastSyncedAt        *time.Time `json:"last_synced_at,omitempty"`
}

func (r *Repository) GetCFSettings(ctx context.Context) (CFSettings, error) {
	item, err := r.readCFSettings(ctx)
	if err == nil {
		return item, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return CFSettings{}, err
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO cf_settings (id) VALUES (1) ON CONFLICT (id) DO NOTHING`); err != nil {
		return CFSettings{}, err
	}
	return r.readCFSettings(ctx)
}

func (r *Repository) readCFSettings(ctx context.Context) (CFSettings, error) {
	var item CFSettings
	var last sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT enabled, sync_interval_minutes, last_sync_at, last_sync_status, last_sync_error
FROM cf_settings
WHERE id = 1
`).Scan(&item.Enabled, &item.SyncIntervalMinutes, &last, &item.LastSyncStatus, &item.LastSyncError)
	if err != nil {
		return CFSettings{}, err
	}
	item.LastSyncAt = nullTimePtr(last)
	return item, nil
}

func (r *Repository) SaveCFSettings(ctx context.Context, enabled bool, interval int) error {
	if interval < 1 || interval > 1440 {
		return fmt.Errorf("sync interval out of range")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO cf_settings (id, enabled, sync_interval_minutes, updated_at)
VALUES (1, $1, $2, NOW())
ON CONFLICT (id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    sync_interval_minutes = EXCLUDED.sync_interval_minutes,
    updated_at = NOW()
`, enabled, interval)
	return err
}

func (r *Repository) TouchCFSync(ctx context.Context, at time.Time, status, errText string) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE cf_settings
SET last_sync_at = $1, last_sync_status = $2, last_sync_error = $3, updated_at = NOW()
WHERE id = 1
`, at, status, errText)
	return err
}

func (r *Repository) ListCFAccounts(ctx context.Context) ([]CFAccount, error) {
	items, err := r.listCFAccounts(ctx, 0)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].TokenEnc = ""
	}
	return items, nil
}

func (r *Repository) ListCFAccountSecrets(ctx context.Context) ([]CFAccount, error) {
	return r.listCFAccounts(ctx, 0)
}

func (r *Repository) GetCFAccountSecret(ctx context.Context, id int64) (CFAccount, error) {
	items, err := r.listCFAccounts(ctx, id)
	if err != nil {
		return CFAccount{}, err
	}
	if len(items) == 0 {
		return CFAccount{}, ErrCFAccountNotFound
	}
	return items[0], nil
}

func (r *Repository) listCFAccounts(ctx context.Context, id int64) ([]CFAccount, error) {
	query := `
SELECT id, name, token_enc, token_hint, cf_account_id, cf_account_name, permissions, status,
       last_verified_at, last_error
FROM cf_accounts
`
	args := []any{}
	if id > 0 {
		query += `WHERE id = $1`
		args = append(args, id)
	}
	query += ` ORDER BY id`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CFAccount{}
	for rows.Next() {
		item, err := scanCFAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanCFAccount(sc interface{ Scan(...any) error }) (CFAccount, error) {
	var item CFAccount
	var perms []byte
	var verified sql.NullTime
	err := sc.Scan(
		&item.ID, &item.Name, &item.TokenEnc, &item.TokenHint,
		&item.CFAccountID, &item.CFAccountName, &perms, &item.Status,
		&verified, &item.LastError,
	)
	if err != nil {
		return CFAccount{}, err
	}
	if len(perms) > 0 {
		item.Permissions = json.RawMessage(perms)
	}
	item.LastVerifiedAt = nullTimePtr(verified)
	return item, nil
}

func (r *Repository) CreateCFAccount(ctx context.Context, name, tokenEnc, hint string) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `
INSERT INTO cf_accounts (name, token_enc, token_hint, status)
VALUES ($1, $2, $3, 'pending')
RETURNING id
`, strings.TrimSpace(name), tokenEnc, hint).Scan(&id)
	return id, err
}

func (r *Repository) UpdateCFAccountToken(ctx context.Context, id int64, tokenEnc, hint string) error {
	res, err := r.db.ExecContext(ctx, `
UPDATE cf_accounts
SET token_enc = $2, token_hint = $3, status = 'pending', last_error = '', updated_at = NOW()
WHERE id = $1
`, id, tokenEnc, hint)
	if err != nil {
		return err
	}
	return cfRowsAffected(res)
}

func (r *Repository) RenameCFAccount(ctx context.Context, id int64, name string) error {
	res, err := r.db.ExecContext(ctx, `
UPDATE cf_accounts
SET name = $2, updated_at = NOW()
WHERE id = $1
`, id, strings.TrimSpace(name))
	if err != nil {
		return err
	}
	return cfRowsAffected(res)
}

func (r *Repository) UpdateCFAccountProbe(ctx context.Context, id int64, in CFAccountProbe) error {
	perms := strings.TrimSpace(string(in.Permissions))
	if perms == "" {
		perms = "{}"
	}
	res, err := r.db.ExecContext(ctx, `
UPDATE cf_accounts SET
    cf_account_id = CASE WHEN $2 <> '' THEN $2 ELSE cf_account_id END,
    cf_account_name = CASE WHEN $3 <> '' THEN $3 ELSE cf_account_name END,
    status = $4,
    last_error = $5,
    permissions = $6::jsonb,
    last_verified_at = $7,
    updated_at = NOW()
WHERE id = $1
`, id, in.CFAccountID, in.CFAccountName, in.Status, in.LastError, perms, in.VerifiedAt)
	if err != nil {
		return err
	}
	return cfRowsAffected(res)
}

func (r *Repository) UpdateCFAccountStatus(ctx context.Context, id int64, status, lastError string, verifiedAt *time.Time, cfAccountID, cfAccountName string) error {
	var verified any
	if verifiedAt != nil {
		verified = *verifiedAt
	}
	res, err := r.db.ExecContext(ctx, `
UPDATE cf_accounts SET
    status = $2,
    last_error = $3,
    last_verified_at = COALESCE($4, last_verified_at),
    cf_account_id = CASE WHEN cf_account_id = '' AND $5 <> '' THEN $5 ELSE cf_account_id END,
    cf_account_name = CASE WHEN cf_account_name = '' AND $6 <> '' THEN $6 ELSE cf_account_name END,
    updated_at = NOW()
WHERE id = $1
`, id, status, lastError, verified, cfAccountID, cfAccountName)
	if err != nil {
		return err
	}
	return cfRowsAffected(res)
}

func (r *Repository) DeleteCFAccount(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM cf_accounts WHERE id = $1`, id)
	if err != nil {
		return err
	}
	return cfRowsAffected(res)
}

func (r *Repository) ListCFZones(ctx context.Context, accountID int64) ([]CFZone, error) {
	query := `
SELECT id, account_id, cf_zone_id, name, status, paused, zone_type, plan_name, plan_legacy_id,
       nameservers, original_nameservers, last_synced_at
FROM cf_zones
`
	args := []any{}
	if accountID > 0 {
		query += `WHERE account_id = $1`
		args = append(args, accountID)
	}
	query += ` ORDER BY name, id`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CFZone{}
	for rows.Next() {
		item, err := scanCFZone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanCFZone(sc interface{ Scan(...any) error }) (CFZone, error) {
	var item CFZone
	var names, original []byte
	var synced sql.NullTime
	err := sc.Scan(
		&item.ID, &item.AccountID, &item.CFZoneID, &item.Name, &item.Status, &item.Paused,
		&item.ZoneType, &item.PlanName, &item.PlanLegacyID, &names, &original, &synced,
	)
	if err != nil {
		return CFZone{}, err
	}
	item.NameServers = decodeStringList(names)
	item.OriginalNameServers = decodeStringList(original)
	item.LastSyncedAt = nullTimePtr(synced)
	return item, nil
}

func (r *Repository) UpsertCFZone(ctx context.Context, z CFZone) error {
	synced := time.Now().UTC()
	if z.LastSyncedAt != nil {
		synced = z.LastSyncedAt.UTC()
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO cf_zones (
    account_id, cf_zone_id, name, status, paused, zone_type, plan_name, plan_legacy_id,
    nameservers, original_nameservers, last_synced_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10::jsonb, $11, NOW()
)
ON CONFLICT (account_id, cf_zone_id) DO UPDATE SET
    name = EXCLUDED.name,
    status = EXCLUDED.status,
    paused = EXCLUDED.paused,
    zone_type = EXCLUDED.zone_type,
    plan_name = EXCLUDED.plan_name,
    plan_legacy_id = EXCLUDED.plan_legacy_id,
    nameservers = EXCLUDED.nameservers,
    original_nameservers = EXCLUDED.original_nameservers,
    last_synced_at = EXCLUDED.last_synced_at,
    updated_at = NOW()
`, z.AccountID, z.CFZoneID, z.Name, z.Status, z.Paused, z.ZoneType, z.PlanName, z.PlanLegacyID,
		stringListJSON(z.NameServers), stringListJSON(z.OriginalNameServers), synced)
	return err
}

func (r *Repository) MarkCFZonesMissing(ctx context.Context, accountID int64, seen []string) error {
	if len(seen) == 0 {
		_, err := r.db.ExecContext(ctx, `
UPDATE cf_zones
SET status = 'missing_remote', updated_at = NOW()
WHERE account_id = $1 AND status <> 'missing_remote'
`, accountID)
		return err
	}
	args := []any{accountID}
	holders := make([]string, len(seen))
	for i, id := range seen {
		args = append(args, id)
		holders[i] = fmt.Sprintf("$%d", i+2)
	}
	query := fmt.Sprintf(`
UPDATE cf_zones
SET status = 'missing_remote', updated_at = NOW()
WHERE account_id = $1 AND cf_zone_id NOT IN (%s) AND status <> 'missing_remote'
`, strings.Join(holders, ","))
	_, err := r.db.ExecContext(ctx, query, args...)
	return err
}

func (r *Repository) ListCFAudit(ctx context.Context, limit int) ([]AuditLogEntry, error) {
	return r.ListAuditLogsByActionPrefix(ctx, "CF_", limit)
}

func cfRowsAffected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrCFAccountNotFound
	}
	return nil
}

func nullTimePtr(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func stringListJSON(items []string) string {
	if items == nil {
		items = []string{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func decodeStringList(raw []byte) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var items []string
	if err := json.Unmarshal(raw, &items); err != nil || items == nil {
		return []string{}
	}
	return items
}
