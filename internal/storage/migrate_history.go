package storage

import (
	"context"
	"time"
)

type MigrationHistoryItem struct {
	Version   string    `json:"version"`
	AppliedAt time.Time `json:"applied_at"`
}

func (r *Repository) ListMigrationHistory(ctx context.Context) ([]MigrationHistoryItem, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT version, applied_at
FROM schema_migrations
ORDER BY applied_at DESC, version DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MigrationHistoryItem
	for rows.Next() {
		var item MigrationHistoryItem
		if err := rows.Scan(&item.Version, &item.AppliedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
