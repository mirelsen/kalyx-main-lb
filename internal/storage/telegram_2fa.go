package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	TelegramPolicyOff      = "OFF"
	TelegramPolicyOptional = "OPTIONAL"
	TelegramPolicyRequired = "REQUIRED"
)

var (
	ErrRecoveryCodeInvalid = errors.New("recovery code invalid")
	ErrTelegramTaken       = errors.New("telegram already bound")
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
	ID         int64
	Username   string
	Role       string
	Status     string
	Bound      bool
	BoundAt    *time.Time
	Generation int64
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
	err = r.db.QueryRowContext(ctx, `
SELECT telegram_user_id, telegram_generation
FROM users
WHERE id = $1
`, userID).Scan(&telegramID, &generation)
	return telegramID.Valid, generation, err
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
SELECT id, username, role, status, telegram_user_id IS NOT NULL, telegram_bound_at, telegram_generation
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
		if err := rows.Scan(&item.ID, &item.Username, &item.Role, &item.Status, &item.Bound, &boundAt, &item.Generation); err != nil {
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
