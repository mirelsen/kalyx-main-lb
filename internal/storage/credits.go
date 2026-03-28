package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type CreditLedgerEntry struct {
	ID          int64          `json:"id"`
	ActorUserID *int64         `json:"actor_user_id,omitempty"`
	FromUserID  *int64         `json:"from_user_id,omitempty"`
	ToUserID    *int64         `json:"to_user_id,omitempty"`
	Amount      float64        `json:"amount"`
	Action      string         `json:"action"`
	Metadata    map[string]any `json:"metadata"`
	CreatedAt   string         `json:"created_at"`
}

func (r *Repository) EnsureUserCredits(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO user_credits (user_id, balance)
VALUES ($1, 0)
ON CONFLICT (user_id) DO NOTHING
`, userID)
	return err
}

func (r *Repository) GetUserCredits(ctx context.Context, userID int64) (float64, error) {
	if userID <= 0 {
		return 0, fmt.Errorf("invalid user id")
	}
	_ = r.EnsureUserCredits(ctx, userID)
	var balance float64
	err := r.db.QueryRowContext(ctx, `SELECT balance::float8 FROM user_credits WHERE user_id = $1`, userID).Scan(&balance)
	return balance, err
}

func (r *Repository) GetLinePrice(ctx context.Context, userID int64) (float64, error) {
	if userID <= 0 {
		return 0, fmt.Errorf("invalid user id")
	}
	var price float64
	err := r.db.QueryRowContext(ctx, `SELECT price::float8 FROM line_pricing WHERE user_id = $1`, userID).Scan(&price)
	if err == sql.ErrNoRows {
		// Fallback default from runtime secret, then hard fallback.
		raw, _ := r.GetRuntimeSecret(ctx, "line_price_default")
		if raw == "" {
			return 1.0, nil
		}
		var parsed float64
		if _, scanErr := fmt.Sscanf(raw, "%f", &parsed); scanErr != nil || parsed <= 0 {
			return 1.0, nil
		}
		return parsed, nil
	}
	return price, err
}

func (r *Repository) SetLinePrice(ctx context.Context, userID int64, price float64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if price <= 0 {
		return fmt.Errorf("invalid line price")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO line_pricing (user_id, price, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (user_id) DO UPDATE SET price = EXCLUDED.price, updated_at = NOW()
`, userID, price)
	return err
}

func (r *Repository) ConsumeCreditsForLine(ctx context.Context, actorUserID *int64, ownerUserID int64, amount float64, action string, metadata map[string]any) error {
	if ownerUserID <= 0 {
		return fmt.Errorf("invalid owner user id")
	}
	if amount <= 0 {
		return nil
	}
	if strings.TrimSpace(action) == "" {
		action = "LINE_CREATE_DEBIT"
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	metaRaw, _ := json.Marshal(metadata)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO user_credits (user_id, balance)
VALUES ($1, 0)
ON CONFLICT (user_id) DO NOTHING
`, ownerUserID); err != nil {
		return err
	}

	var balance float64
	if err := tx.QueryRowContext(ctx, `SELECT balance::float8 FROM user_credits WHERE user_id = $1 FOR UPDATE`, ownerUserID).Scan(&balance); err != nil {
		return err
	}
	if balance < amount {
		return fmt.Errorf("insufficient credits")
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE user_credits
SET balance = balance - $2, updated_at = NOW()
WHERE user_id = $1
`, ownerUserID, amount); err != nil {
		return err
	}

	var actor any = nil
	if actorUserID != nil {
		actor = *actorUserID
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO credit_ledger (actor_user_id, from_user_id, to_user_id, amount, action, metadata)
VALUES ($1, $2, NULL, $3, $4, $5::jsonb)
`, actor, ownerUserID, amount, action, string(metaRaw)); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *Repository) AddCredits(ctx context.Context, actorUserID *int64, userID int64, amount float64, action string, metadata map[string]any) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if amount == 0 {
		return fmt.Errorf("invalid amount")
	}
	if strings.TrimSpace(action) == "" {
		action = "CREDIT_ADD"
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	metaRaw, _ := json.Marshal(metadata)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
INSERT INTO user_credits (user_id, balance) VALUES ($1, 0)
ON CONFLICT (user_id) DO NOTHING
`, userID); err != nil {
		return err
	}
	var balance float64
	if err := tx.QueryRowContext(ctx, `SELECT balance::float8 FROM user_credits WHERE user_id = $1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	if amount < 0 && balance < -amount {
		return fmt.Errorf("insufficient credits")
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE user_credits SET balance = balance + $2, updated_at = NOW()
WHERE user_id = $1
`, userID, amount); err != nil {
		return err
	}
	var actor any = nil
	if actorUserID != nil {
		actor = *actorUserID
	}
	ledgerAmount := amount
	var fromUserID any = nil
	var toUserID any = userID
	if amount < 0 {
		ledgerAmount = -amount
		fromUserID = userID
		toUserID = nil
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO credit_ledger (actor_user_id, from_user_id, to_user_id, amount, action, metadata)
VALUES ($1, $2, $3, $4, $5, $6::jsonb)
`, actor, fromUserID, toUserID, ledgerAmount, action, string(metaRaw)); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) CreditTransfer(ctx context.Context, actorUserID, fromUserID, toUserID int64, amount float64, metadata map[string]any) error {
	if fromUserID <= 0 || toUserID <= 0 || fromUserID == toUserID {
		return fmt.Errorf("invalid transfer users")
	}
	if amount <= 0 {
		return fmt.Errorf("invalid amount")
	}
	if metadata == nil {
		metadata = map[string]any{}
	}
	metaRaw, _ := json.Marshal(metadata)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
INSERT INTO user_credits (user_id, balance) VALUES ($1, 0)
ON CONFLICT (user_id) DO NOTHING
`, fromUserID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO user_credits (user_id, balance) VALUES ($1, 0)
ON CONFLICT (user_id) DO NOTHING
`, toUserID); err != nil {
		return err
	}
	var fromBalance float64
	if err := tx.QueryRowContext(ctx, `SELECT balance::float8 FROM user_credits WHERE user_id = $1 FOR UPDATE`, fromUserID).Scan(&fromBalance); err != nil {
		return err
	}
	var toBalance float64
	if err := tx.QueryRowContext(ctx, `SELECT balance::float8 FROM user_credits WHERE user_id = $1 FOR UPDATE`, toUserID).Scan(&toBalance); err != nil {
		return err
	}
	if fromBalance < amount {
		return fmt.Errorf("insufficient credits")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_credits SET balance = balance - $2, updated_at = NOW() WHERE user_id = $1`, fromUserID, amount); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE user_credits SET balance = balance + $2, updated_at = NOW() WHERE user_id = $1`, toUserID, amount); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO credit_ledger (actor_user_id, from_user_id, to_user_id, amount, action, metadata)
VALUES ($1, $2, $3, $4, 'CREDIT_TRANSFER', $5::jsonb)
`, actorUserID, fromUserID, toUserID, amount, string(metaRaw)); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) ListCreditLedger(ctx context.Context, userID *int64, limit int) ([]CreditLedgerEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	query := `
SELECT id, actor_user_id, from_user_id, to_user_id, amount::float8, action, metadata, created_at
FROM credit_ledger
`
	args := []any{}
	if userID != nil {
		query += ` WHERE from_user_id = $1 OR to_user_id = $1`
		args = append(args, *userID)
	}
	query += ` ORDER BY id DESC LIMIT `
	query += fmt.Sprintf("%d", limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CreditLedgerEntry, 0, limit)
	for rows.Next() {
		var (
			item      CreditLedgerEntry
			actorID   sql.NullInt64
			fromID    sql.NullInt64
			toID      sql.NullInt64
			metaRaw   []byte
			createdAt time.Time
		)
		if err := rows.Scan(&item.ID, &actorID, &fromID, &toID, &item.Amount, &item.Action, &metaRaw, &createdAt); err != nil {
			return nil, err
		}
		if actorID.Valid {
			v := actorID.Int64
			item.ActorUserID = &v
		}
		if fromID.Valid {
			v := fromID.Int64
			item.FromUserID = &v
		}
		if toID.Valid {
			v := toID.Int64
			item.ToUserID = &v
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

func (r *Repository) DeleteCreditLedger(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx, `DELETE FROM credit_ledger`)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}

func (r *Repository) DeleteCreditLedgerOlderThanDays(ctx context.Context, days int) (int64, error) {
	if days < 1 {
		days = 1
	}
	res, err := r.db.ExecContext(ctx, `
DELETE FROM credit_ledger
WHERE created_at < NOW() - make_interval(days => $1)
`, days)
	if err != nil {
		return 0, err
	}
	affected, _ := res.RowsAffected()
	return affected, nil
}
