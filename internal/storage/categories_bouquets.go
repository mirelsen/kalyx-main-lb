package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Bouquet struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	URLName     string    `json:"url_name"`
	ContentType string    `json:"content_type"`
	ListOrder   int       `json:"list_order"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type BouquetItem struct {
	ID          int64  `json:"id"`
	BouquetID   int64  `json:"bouquet_id"`
	ContentType string `json:"content_type"`
	ContentID   int64  `json:"content_id"`
}

type LineSuperBouquets struct {
	MoviesEnabled bool `json:"movies_enabled"`
	ShowsEnabled  bool `json:"shows_enabled"`
}

func (r *Repository) ListBouquets(ctx context.Context, includeDisabled bool, contentType string) ([]Bouquet, error) {
	query := `
SELECT id, name, url_name, content_type, COALESCE(list_order, 0), description, status, created_at, updated_at
FROM bouquets
WHERE 1=1
`
	args := []any{}
	if contentType != "" {
		query += fmt.Sprintf(" AND content_type = $%d", len(args)+1)
		args = append(args, contentType)
	}
	if !includeDisabled {
		query += " AND status = 'active'"
	}
	query += " ORDER BY COALESCE(list_order, 0) ASC, id ASC"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bouquet{}
	for rows.Next() {
		var item Bouquet
		if err := rows.Scan(&item.ID, &item.Name, &item.URLName, &item.ContentType, &item.ListOrder, &item.Description, &item.Status, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) CreateBouquet(ctx context.Context, item Bouquet) (Bouquet, error) {
	var out Bouquet
	err := r.db.QueryRowContext(ctx, `
INSERT INTO bouquets (name, url_name, content_type, list_order, description, status, created_at, updated_at)
VALUES ($1,$2,$3,(SELECT COALESCE(MAX(list_order), 0) + 1 FROM bouquets),$4,$5,NOW(),NOW())
RETURNING id, name, url_name, content_type, COALESCE(list_order, 0), description, status, created_at, updated_at
`, item.Name, item.URLName, item.ContentType, item.Description, item.Status).Scan(
		&out.ID, &out.Name, &out.URLName, &out.ContentType, &out.ListOrder, &out.Description, &out.Status, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Bouquet{}, err
	}
	return out, nil
}

func (r *Repository) GetBouquetByID(ctx context.Context, id int64) (Bouquet, error) {
	var out Bouquet
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, url_name, content_type, COALESCE(list_order, 0), description, status, created_at, updated_at
FROM bouquets
WHERE id = $1
`, id).Scan(&out.ID, &out.Name, &out.URLName, &out.ContentType, &out.ListOrder, &out.Description, &out.Status, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return Bouquet{}, err
	}
	return out, nil
}

func (r *Repository) UpdateBouquet(ctx context.Context, item Bouquet) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE bouquets
SET name = $2,
    url_name = $3,
    content_type = $4,
    description = $5,
    status = $6,
    updated_at = NOW()
WHERE id = $1
`, item.ID, item.Name, item.URLName, item.ContentType, item.Description, item.Status)
	return err
}

func (r *Repository) ReorderBouquets(ctx context.Context, orderedIDs []int64) error {
	if len(orderedIDs) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range orderedIDs {
		if id <= 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE bouquets
SET list_order = $2,
    updated_at = NOW()
WHERE id = $1
`, id, i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) DeleteBouquet(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM bouquets WHERE id = $1`, id)
	return err
}

func (r *Repository) ListBouquetItems(ctx context.Context, bouquetID int64) ([]BouquetItem, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, bouquet_id, content_type, content_id
FROM bouquet_items
WHERE bouquet_id = $1
ORDER BY id ASC
`, bouquetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BouquetItem{}
	for rows.Next() {
		var item BouquetItem
		if err := rows.Scan(&item.ID, &item.BouquetID, &item.ContentType, &item.ContentID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) ReplaceBouquetItems(ctx context.Context, bouquetID int64, items []BouquetItem) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM bouquet_items WHERE bouquet_id = $1`, bouquetID); err != nil {
		return err
	}
	for _, item := range items {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO bouquet_items (bouquet_id, content_type, content_id)
VALUES ($1, $2, $3)
ON CONFLICT (bouquet_id, content_type, content_id) DO NOTHING
`, bouquetID, item.ContentType, item.ContentID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ListLineBouquetIDs(ctx context.Context, lineID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT bouquet_id
FROM line_bouquets
WHERE line_id = $1
ORDER BY id ASC
`, lineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r *Repository) ReplaceLineBouquets(ctx context.Context, lineID int64, bouquetIDs []int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM line_bouquets WHERE line_id = $1`, lineID); err != nil {
		return err
	}
	for _, bouquetID := range bouquetIDs {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO line_bouquets (line_id, bouquet_id)
VALUES ($1, $2)
ON CONFLICT (line_id, bouquet_id) DO NOTHING
`, lineID, bouquetID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ListActiveVODSeriesBouquetIDs(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id
FROM bouquets
WHERE status = 'active'
  AND content_type IN ('vod', 'series')
ORDER BY id ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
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

func (r *Repository) ListActiveBouquetIDsByType(ctx context.Context, contentType string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id
FROM bouquets
WHERE status = 'active'
  AND content_type = $1
ORDER BY id ASC
`, contentType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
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

func (r *Repository) GetLineSuperBouquets(ctx context.Context, lineID int64) (LineSuperBouquets, error) {
	var out LineSuperBouquets
	err := r.db.QueryRowContext(ctx, `
SELECT movies_enabled, shows_enabled
FROM line_super_bouquets
WHERE line_id = $1
`, lineID).Scan(&out.MoviesEnabled, &out.ShowsEnabled)
	if err == nil {
		return out, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return LineSuperBouquets{}, err
	}

	// Fallback for legacy rows not yet configured in line_super_bouquets.
	err = r.db.QueryRowContext(ctx, `
SELECT
    COALESCE(BOOL_OR(b.content_type = 'vod' AND b.status = 'active'), FALSE) AS movies_enabled,
    COALESCE(BOOL_OR(b.content_type = 'series' AND b.status = 'active'), FALSE) AS shows_enabled
FROM line_bouquets lb
JOIN bouquets b ON b.id = lb.bouquet_id
WHERE lb.line_id = $1
`, lineID).Scan(&out.MoviesEnabled, &out.ShowsEnabled)
	if err != nil {
		return LineSuperBouquets{}, err
	}
	return out, nil
}

func (r *Repository) UpsertLineSuperBouquets(ctx context.Context, lineID int64, super LineSuperBouquets) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO line_super_bouquets (line_id, movies_enabled, shows_enabled, created_at, updated_at)
VALUES ($1, $2, $3, NOW(), NOW())
ON CONFLICT (line_id) DO UPDATE
SET movies_enabled = EXCLUDED.movies_enabled,
    shows_enabled = EXCLUDED.shows_enabled,
    updated_at = NOW()
`, lineID, super.MoviesEnabled, super.ShowsEnabled)
	return err
}

func (r *Repository) AddBouquetToLinesBySuperType(ctx context.Context, bouquetID int64, superType string) error {
	if bouquetID <= 0 {
		return nil
	}
	switch superType {
	case "movies":
	case "shows":
	default:
		return fmt.Errorf("invalid superType")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO line_bouquets (line_id, bouquet_id)
SELECT lsb.line_id, $1
FROM line_super_bouquets lsb
WHERE CASE
    WHEN $2 = 'movies' THEN lsb.movies_enabled
    WHEN $2 = 'shows' THEN lsb.shows_enabled
    ELSE FALSE
END
ON CONFLICT (line_id, bouquet_id) DO NOTHING
`, bouquetID, superType)
	return err
}
