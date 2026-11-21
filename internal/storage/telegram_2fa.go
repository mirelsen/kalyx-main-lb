package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	TelegramPolicyOff      = "OFF"
	TelegramPolicyOptional = "OPTIONAL"
	TelegramPolicyRequired = "REQUIRED"
)

var (
	ErrRecoveryCodeInvalid        = errors.New("recovery code invalid")
	ErrTelegramTaken              = errors.New("telegram already bound")
	ErrResellerTelegramIDRequired = errors.New("reseller telegram id required")
	ErrResellerTelegramOnly       = errors.New("telegram id is reseller only")
)

type TelegramPolicy struct {
	GlobalEnabled     bool
	ResellerPolicy    string
	SubresellerPolicy string
	EpochGlobal       int64
	EpochReseller     int64
	EpochSubreseller  int64
}

type TelegramBotRecord struct {
	TokenCiphertext          string
	BotUsername              string
	WebhookSecretCiphertext  string
	PreviousSecretCiphertext string
	PreviousSecretUntil      *time.Time
}

type TelegramAccount struct {
	ID             int64
	Username       string
	Role           string
	Status         string
	Bound          bool
	BoundAt        *time.Time
	Generation     int64
	TelegramUserID int64
	OTPEnabled     bool
}

type TelegramSessionGate struct {
	EpochGlobal int64
	EpochRole   int64
	Generation  int64
}

func RecoveryCodeHash(encKey, code string) string {
	mac := hmac.New(sha256.New, []byte(encKey))
	_, _ = mac.Write([]byte(normalizeRecoveryCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

func normalizeRecoveryCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

func (r *Repository) GetTelegramPolicy(ctx context.Context) (TelegramPolicy, error) {
	var policy TelegramPolicy
	err := r.db.QueryRowContext(ctx, `
SELECT global_enabled, reseller_policy, subreseller_policy,
       policy_epoch_global, policy_epoch_reseller, policy_epoch_subreseller
FROM panel_telegram_policy
WHERE id = 1
`).Scan(
		&policy.GlobalEnabled,
		&policy.ResellerPolicy,
		&policy.SubresellerPolicy,
		&policy.EpochGlobal,
		&policy.EpochReseller,
		&policy.EpochSubreseller,
	)
	return policy, err
}

func (r *Repository) SaveTelegramPolicy(ctx context.Context, globalEnabled bool, resellerPolicy, subresellerPolicy string) (TelegramPolicy, error) {
	var policy TelegramPolicy
	err := r.db.QueryRowContext(ctx, `
UPDATE panel_telegram_policy
SET global_enabled = $1,
    reseller_policy = $2,
    subreseller_policy = $3,
    policy_epoch_global = policy_epoch_global + CASE WHEN global_enabled IS DISTINCT FROM $1 THEN 1 ELSE 0 END,
    policy_epoch_reseller = policy_epoch_reseller + CASE WHEN reseller_policy IS DISTINCT FROM $2 THEN 1 ELSE 0 END,
    policy_epoch_subreseller = policy_epoch_subreseller + CASE WHEN subreseller_policy IS DISTINCT FROM $3 THEN 1 ELSE 0 END,
    updated_at = NOW()
WHERE id = 1
RETURNING global_enabled, reseller_policy, subreseller_policy,
          policy_epoch_global, policy_epoch_reseller, policy_epoch_subreseller
`, globalEnabled, resellerPolicy, subresellerPolicy).Scan(
		&policy.GlobalEnabled,
		&policy.ResellerPolicy,
		&policy.SubresellerPolicy,
		&policy.EpochGlobal,
		&policy.EpochReseller,
		&policy.EpochSubreseller,
	)
	return policy, err
}

func (r *Repository) GetTelegramBot(ctx context.Context) (TelegramBotRecord, error) {
	var record TelegramBotRecord
	var until sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT token_ciphertext, bot_username, webhook_secret_ciphertext,
       previous_webhook_secret_ciphertext, previous_webhook_secret_until
FROM panel_telegram_bot
WHERE id = 1
`).Scan(
		&record.TokenCiphertext,
		&record.BotUsername,
		&record.WebhookSecretCiphertext,
		&record.PreviousSecretCiphertext,
		&until,
	)
	if until.Valid {
		value := until.Time
		record.PreviousSecretUntil = &value
	}
	return record, err
}

func (r *Repository) SaveTelegramBot(ctx context.Context, record TelegramBotRecord) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE panel_telegram_bot
SET token_ciphertext = $1,
    bot_username = $2,
    webhook_secret_ciphertext = $3,
    previous_webhook_secret_ciphertext = $4,
    previous_webhook_secret_until = $5,
    updated_at = NOW()
WHERE id = 1
`, record.TokenCiphertext, record.BotUsername, record.WebhookSecretCiphertext, record.PreviousSecretCiphertext, record.PreviousSecretUntil)
	return err
}

func (r *Repository) TelegramSessionGate(ctx context.Context, userID int64, role string) (TelegramSessionGate, error) {
	var gate TelegramSessionGate
	err := r.db.QueryRowContext(ctx, `
SELECT p.policy_epoch_global,
       CASE
         WHEN $2 = 'RESELLER' THEN p.policy_epoch_reseller
         WHEN $2 = 'SUBRESELLER' THEN p.policy_epoch_subreseller
         ELSE 0
       END,
       u.telegram_generation
FROM panel_telegram_policy p
JOIN users u ON u.id = $1
WHERE p.id = 1
`, userID, strings.ToUpper(strings.TrimSpace(role))).Scan(&gate.EpochGlobal, &gate.EpochRole, &gate.Generation)
	return gate, err
}

func (r *Repository) TelegramChatID(ctx context.Context, userID int64) (int64, bool, error) {
	var chatID sql.NullInt64
	err := r.db.QueryRowContext(ctx, `SELECT telegram_user_id FROM users WHERE id = $1`, userID).Scan(&chatID)
	if err != nil || !chatID.Valid {
		return 0, false, err
	}
	return chatID.Int64, true, nil
}

func (r *Repository) TelegramBinding(ctx context.Context, userID int64) (bound bool, generation int64, err error) {
	var telegramID sql.NullInt64
	var role string
	err = r.db.QueryRowContext(ctx, `
SELECT role, telegram_user_id, telegram_generation
FROM users
WHERE id = $1
`, userID).Scan(&role, &telegramID, &generation)
	if err != nil {
		return false, 0, err
	}
	if telegramID.Valid {
		return true, generation, nil
	}
	if strings.ToUpper(strings.TrimSpace(role)) != "ADMIN" {
		return false, generation, nil
	}
	var extra int
	err = r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM panel_admin_telegram WHERE user_id = $1`, userID).Scan(&extra)
	return extra > 0, generation, err
}

type AdminTelegramDestination struct {
	TelegramUserID int64
	Label          string
}

func (r *Repository) ListAdminTelegramDestinations(ctx context.Context, userID int64) ([]AdminTelegramDestination, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT telegram_user_id, label
FROM (
    SELECT telegram_user_id, ''::text AS label, telegram_bound_at AS created_at
    FROM users
    WHERE id = $1 AND UPPER(TRIM(role)) = 'ADMIN' AND telegram_user_id IS NOT NULL
    UNION
    SELECT telegram_user_id, label, created_at
    FROM panel_admin_telegram
    WHERE user_id = $1
) AS destinations
ORDER BY created_at NULLS FIRST, telegram_user_id
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[int64]struct{}{}
	var out []AdminTelegramDestination
	for rows.Next() {
		var item AdminTelegramDestination
		if err := rows.Scan(&item.TelegramUserID, &item.Label); err != nil {
			return nil, err
		}
		if _, ok := seen[item.TelegramUserID]; ok {
			continue
		}
		seen[item.TelegramUserID] = struct{}{}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) AdminTelegramAllowed(ctx context.Context, userID, chatID int64) (bool, error) {
	if userID <= 0 || chatID <= 0 {
		return false, nil
	}
	var allowed bool
	err := r.db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM users
    WHERE id = $1 AND UPPER(TRIM(role)) = 'ADMIN' AND telegram_user_id = $2
) OR EXISTS (
    SELECT 1 FROM panel_admin_telegram
    WHERE user_id = $1 AND telegram_user_id = $2
)
`, userID, chatID).Scan(&allowed)
	return allowed, err
}

func (r *Repository) CountAdminTelegramDestinations(ctx context.Context, userID int64) (int, error) {
	items, err := r.ListAdminTelegramDestinations(ctx, userID)
	return len(items), err
}

func (r *Repository) AddAdminTelegramDestination(ctx context.Context, userID, chatID int64, label string) error {
	if userID <= 0 || chatID <= 0 {
		return fmt.Errorf("invalid telegram destination")
	}
	label = strings.TrimSpace(label)
	var role string
	var own sql.NullInt64
	err := r.db.QueryRowContext(ctx, `SELECT role, telegram_user_id FROM users WHERE id = $1`, userID).Scan(&role, &own)
	if err != nil {
		return err
	}
	if strings.ToUpper(strings.TrimSpace(role)) != "ADMIN" {
		return fmt.Errorf("telegram destination is admin only")
	}
	var taken int
	err = r.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM users
WHERE telegram_user_id = $1 AND id <> $2
  AND UPPER(TRIM(role)) NOT IN ('RESELLER', 'SUBRESELLER')
`, chatID, userID).Scan(&taken)
	if err != nil {
		return err
	}
	if taken > 0 {
		return ErrTelegramTaken
	}
	var exists int
	err = r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM panel_admin_telegram WHERE telegram_user_id = $1`, chatID).Scan(&exists)
	if err != nil {
		return err
	}
	if exists > 0 || (own.Valid && own.Int64 == chatID) {
		return ErrTelegramTaken
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO panel_admin_telegram (user_id, telegram_user_id, label)
VALUES ($1, $2, $3)
`, userID, chatID, label)
	return err
}

func (r *Repository) RemoveAdminTelegramDestination(ctx context.Context, userID, chatID int64) error {
	if userID <= 0 || chatID <= 0 {
		return sql.ErrNoRows
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM panel_admin_telegram WHERE user_id = $1 AND telegram_user_id = $2`, userID, chatID)
	if err != nil {
		return err
	}
	removed, _ := result.RowsAffected()
	cleared, err := r.db.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = NULL,
    telegram_bound_at = NULL
WHERE id = $1 AND UPPER(TRIM(role)) = 'ADMIN' AND telegram_user_id = $2
`, userID, chatID)
	if err != nil {
		return err
	}
	clearedRows, _ := cleared.RowsAffected()
	if removed+clearedRows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *Repository) ClearAdminTelegramAccess(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("telegram recovery is admin only")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, userID).Scan(&role); err != nil {
		return err
	}
	if strings.ToUpper(strings.TrimSpace(role)) != "ADMIN" {
		return fmt.Errorf("telegram recovery is admin only")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM panel_admin_telegram WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = NULL,
    telegram_bound_at = NULL
WHERE id = $1 AND UPPER(TRIM(role)) = 'ADMIN'
`, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) BindTelegram(ctx context.Context, userID, telegramUserID int64) (int64, error) {
	var generation int64
	err := r.db.QueryRowContext(ctx, `
UPDATE users
SET telegram_user_id = $2,
    telegram_bound_at = NOW(),
    telegram_generation = telegram_generation + 1
WHERE id = $1
  AND role IN ('ADMIN', 'RESELLER', 'SUBRESELLER')
RETURNING telegram_generation
`, userID, telegramUserID).Scan(&generation)
	if err == nil {
		return generation, nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "users_telegram_user_id_key") {
		return 0, ErrTelegramTaken
	}
	return 0, err
}

func (r *Repository) ClearTelegramBinding(ctx context.Context, userID int64) error {
	result, err := r.db.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = NULL,
    telegram_bound_at = NULL,
    telegram_otp_enabled = FALSE,
    telegram_generation = telegram_generation + 1
WHERE id = $1
  AND role IN ('RESELLER', 'SUBRESELLER')
`, userID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *Repository) CountUnusedRecoveryCodes(ctx context.Context, userID int64) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*)
FROM panel_recovery_codes
WHERE user_id = $1 AND used_at IS NULL
`, userID).Scan(&count)
	return count, err
}

func (r *Repository) InsertRecoveryCodes(ctx context.Context, userID int64, hashes []string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM panel_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return err
	}
	for _, hash := range hashes {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO panel_recovery_codes (user_id, code_hash)
VALUES ($1, $2)
`, userID, hash); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeRecoveryCode locks one unused recovery code.
// stage may write only an inactive session. confirm runs before commit.
// activate runs only after the commit succeeds and is the first point at which
// the session may become usable. If activate fails, discard removes the inactive
// session and the code stays used. If commit fails, the code stays unused.
func (r *Repository) ConsumeRecoveryCode(ctx context.Context, userID int64, codeHash string, stage, confirm, activate, discard func() error) error {
	if stage == nil || confirm == nil || activate == nil || discard == nil {
		return errors.New("recovery activation incomplete")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	var id int64
	err = tx.QueryRowContext(ctx, `
SELECT id
FROM panel_recovery_codes
WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL
FOR UPDATE
`, userID, codeHash).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRecoveryCodeInvalid
	}
	if err != nil {
		return err
	}
	if err := stage(); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
UPDATE panel_recovery_codes
SET used_at = NOW()
WHERE id = $1 AND used_at IS NULL
`, id)
	if err != nil {
		if discardErr := discard(); discardErr != nil {
			return errors.Join(err, discardErr)
		}
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		if discardErr := discard(); discardErr != nil {
			return errors.Join(err, discardErr)
		}
		return err
	}
	if rows != 1 {
		if discardErr := discard(); discardErr != nil {
			return errors.Join(ErrRecoveryCodeInvalid, discardErr)
		}
		return ErrRecoveryCodeInvalid
	}
	if err := confirm(); err != nil {
		if discardErr := discard(); discardErr != nil {
			return errors.Join(err, discardErr)
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		committed = true
		if discardErr := discard(); discardErr != nil {
			return errors.Join(err, discardErr)
		}
		return err
	}
	committed = true
	if err := activate(); err != nil {
		if discardErr := discard(); discardErr != nil {
			return errors.Join(err, discardErr)
		}
		return err
	}
	return nil
}

func (r *Repository) ListTelegramAccounts(ctx context.Context) ([]TelegramAccount, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, username, role, status, telegram_user_id IS NOT NULL, telegram_bound_at, telegram_generation,
       COALESCE(telegram_user_id, 0), telegram_otp_enabled
FROM users
WHERE role IN ('ADMIN', 'RESELLER', 'SUBRESELLER')
ORDER BY role, username
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []TelegramAccount
	for rows.Next() {
		var item TelegramAccount
		var boundAt sql.NullTime
		if err := rows.Scan(&item.ID, &item.Username, &item.Role, &item.Status, &item.Bound, &boundAt, &item.Generation, &item.TelegramUserID, &item.OTPEnabled); err != nil {
			return nil, err
		}
		if boundAt.Valid {
			value := boundAt.Time
			item.BoundAt = &value
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func resellerPanelRole(role string) bool {
	switch strings.ToUpper(strings.TrimSpace(role)) {
	case "RESELLER", "SUBRESELLER":
		return true
	default:
		return false
	}
}

func (r *Repository) ResellerTelegramLogin(ctx context.Context, userID int64) (enabled bool, chatID int64, err error) {
	var role string
	var flag bool
	var telegramID sql.NullInt64
	err = r.db.QueryRowContext(ctx, `
SELECT role, telegram_otp_enabled, telegram_user_id
FROM users
WHERE id = $1
`, userID).Scan(&role, &flag, &telegramID)
	if err != nil || !resellerPanelRole(role) || !flag {
		return false, 0, err
	}
	if telegramID.Valid {
		chatID = telegramID.Int64
	}
	return true, chatID, nil
}

func (r *Repository) SetResellerTelegramID(ctx context.Context, userID, chatID int64) error {
	if userID <= 0 || chatID <= 0 {
		return fmt.Errorf("invalid telegram id")
	}
	var role string
	if err := r.db.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, userID).Scan(&role); err != nil {
		return err
	}
	if !resellerPanelRole(role) {
		return ErrResellerTelegramOnly
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var otherRole string
	err = tx.QueryRowContext(ctx, `
SELECT role FROM users
WHERE telegram_user_id = $1 AND id <> $2
`, chatID, userID).Scan(&otherRole)
	if err == nil && strings.ToUpper(strings.TrimSpace(otherRole)) != "ADMIN" {
		return ErrTelegramTaken
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO panel_admin_telegram (user_id, telegram_user_id)
SELECT id, telegram_user_id
FROM users
WHERE telegram_user_id = $1 AND UPPER(TRIM(role)) = 'ADMIN'
ON CONFLICT (telegram_user_id) DO NOTHING
`, chatID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = NULL,
    telegram_bound_at = NULL
WHERE telegram_user_id = $1 AND UPPER(TRIM(role)) = 'ADMIN'
`, chatID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = $2,
    telegram_bound_at = NOW()
WHERE id = $1
  AND role IN ('RESELLER', 'SUBRESELLER')
`, userID, chatID); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "users_telegram_user_id_key") {
			return ErrTelegramTaken
		}
		return err
	}
	return tx.Commit()
}

func (r *Repository) RestoreResellerTelegramID(ctx context.Context, userID, chatID int64) error {
	if chatID <= 0 {
		_, err := r.db.ExecContext(ctx, `
UPDATE users
SET telegram_user_id = NULL,
    telegram_bound_at = NULL
WHERE id = $1
  AND role IN ('RESELLER', 'SUBRESELLER')
`, userID)
		return err
	}
	return r.SetResellerTelegramID(ctx, userID, chatID)
}

func (r *Repository) SetResellerTelegramEnabled(ctx context.Context, userID int64, enabled bool) error {
	if userID <= 0 {
		return sql.ErrNoRows
	}
	query := `
UPDATE users
SET telegram_otp_enabled = FALSE
WHERE id = $1
  AND role IN ('RESELLER', 'SUBRESELLER')
`
	if enabled {
		query = `
UPDATE users
SET telegram_otp_enabled = TRUE
WHERE id = $1
  AND role IN ('RESELLER', 'SUBRESELLER')
  AND telegram_user_id IS NOT NULL
`
	}
	result, err := r.db.ExecContext(ctx, query, userID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		if enabled {
			return ErrResellerTelegramIDRequired
		}
		return sql.ErrNoRows
	}
	return nil
}

func (r *Repository) SoleAdmin(ctx context.Context) (int64, string, error) {
	var id int64
	var username string
	err := r.db.QueryRowContext(ctx, `
SELECT id, username
FROM users
WHERE UPPER(TRIM(role)) = 'ADMIN'
ORDER BY id
`).Scan(&id, &username)
	if err != nil {
		return 0, "", err
	}
	var extra int
	if err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM users WHERE UPPER(TRIM(role)) = 'ADMIN' AND id <> $1
`, id).Scan(&extra); err != nil {
		return 0, "", err
	}
	if extra > 0 {
		return 0, "", errors.New("multiple admin accounts")
	}
	return id, username, nil
}
