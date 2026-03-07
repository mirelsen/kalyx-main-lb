package storage

import (
	"context"
	"database/sql"
)

func (r *Repository) GetRuntimeSecret(ctx context.Context, key string) (string, error) {
	var value string
	err := r.db.QueryRowContext(ctx, `
SELECT value
FROM runtime_secrets
WHERE key = $1
`, key).Scan(&value)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	return value, nil
}

func (r *Repository) UpsertRuntimeSecret(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO runtime_secrets (key, value, updated_at)
VALUES ($1, $2, NOW())
ON CONFLICT (key) DO UPDATE
SET value = EXCLUDED.value,
    updated_at = NOW()
`, key, value)
	return err
}
