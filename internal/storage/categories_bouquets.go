package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type Category struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	URLName   string    `json:"url_name"`
	Type      string    `json:"type"`
	ParentID  *int64    `json:"parent_id,omitempty"`
	SortOrder int       `json:"sort_order"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Bouquet struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	URLName     string    `json:"url_name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	OwnerType   string    `json:"owner_type"`
	OwnerID     *int64    `json:"owner_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type BouquetItem struct {
	ID          int64  `json:"id"`
	BouquetID   int64  `json:"bouquet_id"`
	ContentType string `json:"content_type"`
	ContentID   int64  `json:"content_id"`
}

func (r *Repository) ListCategories(ctx context.Context, categoryType string, includeDisabled bool) ([]Category, error) {
	query := `
SELECT id, name, url_name, type, parent_id, sort_order, status, created_at, updated_at
FROM categories
WHERE 1=1
`
	args := []any{}
	categoryType = strings.ToLower(strings.TrimSpace(categoryType))
	if categoryType != "" {
		query += fmt.Sprintf(" AND type = $%d", len(args)+1)
		args = append(args, categoryType)
	}
	if !includeDisabled {
		query += " AND status = 'active'"
	}
	query += " ORDER BY sort_order ASC, id ASC"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var item Category
		var parentID sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &item.URLName, &item.Type, &parentID, &item.SortOrder, &item.Status, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if parentID.Valid {
			v := parentID.Int64
			item.ParentID = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) CreateCategory(ctx context.Context, item Category) (Category, error) {
	var out Category
	var parentID sql.NullInt64
	if item.ParentID != nil && *item.ParentID > 0 {
		parentID = sql.NullInt64{Int64: *item.ParentID, Valid: true}
	}
	if err := r.db.QueryRowContext(ctx, `
INSERT INTO categories (name, url_name, type, parent_id, sort_order, status, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW())
RETURNING id, name, url_name, type, parent_id, sort_order, status, created_at, updated_at
`, item.Name, item.URLName, item.Type, parentID, item.SortOrder, item.Status).Scan(
		&out.ID, &out.Name, &out.URLName, &out.Type, &parentID, &out.SortOrder, &out.Status, &out.CreatedAt, &out.UpdatedAt,
	); err != nil {
		return Category{}, err
	}
	if parentID.Valid {
		v := parentID.Int64
		out.ParentID = &v
	}
	return out, nil
}

func (r *Repository) GetCategoryByID(ctx context.Context, id int64) (Category, error) {
	var out Category
	var parentID sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, url_name, type, parent_id, sort_order, status, created_at, updated_at
FROM categories
WHERE id = $1
`, id).Scan(&out.ID, &out.Name, &out.URLName, &out.Type, &parentID, &out.SortOrder, &out.Status, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return Category{}, err
	}
	if parentID.Valid {
		v := parentID.Int64
		out.ParentID = &v
	}
	return out, nil
}

func (r *Repository) UpdateCategory(ctx context.Context, item Category) error {
	var parentID any
	if item.ParentID != nil && *item.ParentID > 0 {
		parentID = *item.ParentID
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE categories
SET name = $2,
    url_name = $3,
    type = $4,
    parent_id = $5,
    sort_order = $6,
    status = $7,
    updated_at = NOW()
WHERE id = $1
`, item.ID, item.Name, item.URLName, item.Type, parentID, item.SortOrder, item.Status)
	return err
}

func (r *Repository) DeleteCategory(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM categories WHERE id = $1`, id)
	return err
}

func (r *Repository) ReplaceCategoryOrder(ctx context.Context, ids []int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for idx, id := range ids {
		if _, err := tx.ExecContext(ctx, `
UPDATE categories
SET sort_order = $2, updated_at = NOW()
WHERE id = $1
`, id, idx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) ListBouquets(ctx context.Context, includeDisabled bool, ownerUserID int64, includeOwned bool) ([]Bouquet, error) {
	query := `
SELECT id, name, url_name, description, status, owner_type, owner_id, created_at, updated_at
FROM bouquets
WHERE 1=1
`
	args := []any{}
	if !includeDisabled {
		query += " AND status = 'active'"
	}
	if includeOwned && ownerUserID > 0 {
		query += fmt.Sprintf(" AND (owner_type = 'system' OR (owner_type = 'reseller' AND owner_id = $%d))", len(args)+1)
		args = append(args, ownerUserID)
	} else if ownerUserID > 0 {
		query += fmt.Sprintf(" AND owner_id = $%d", len(args)+1)
		args = append(args, ownerUserID)
	}
	query += " ORDER BY id DESC"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bouquet{}
	for rows.Next() {
		var item Bouquet
		var ownerID sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &item.URLName, &item.Description, &item.Status, &item.OwnerType, &ownerID, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		if ownerID.Valid {
			v := ownerID.Int64
			item.OwnerID = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) CreateBouquet(ctx context.Context, item Bouquet) (Bouquet, error) {
	var out Bouquet
	var ownerID sql.NullInt64
	if item.OwnerID != nil && *item.OwnerID > 0 {
		ownerID = sql.NullInt64{Int64: *item.OwnerID, Valid: true}
	}
	err := r.db.QueryRowContext(ctx, `
INSERT INTO bouquets (name, url_name, description, status, owner_type, owner_id, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,NOW(),NOW())
RETURNING id, name, url_name, description, status, owner_type, owner_id, created_at, updated_at
`, item.Name, item.URLName, item.Description, item.Status, item.OwnerType, ownerID).Scan(
		&out.ID, &out.Name, &out.URLName, &out.Description, &out.Status, &out.OwnerType, &ownerID, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Bouquet{}, err
	}
	if ownerID.Valid {
		v := ownerID.Int64
		out.OwnerID = &v
	}
	return out, nil
}

func (r *Repository) GetBouquetByID(ctx context.Context, id int64) (Bouquet, error) {
	var out Bouquet
	var ownerID sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT id, name, url_name, description, status, owner_type, owner_id, created_at, updated_at
FROM bouquets
WHERE id = $1
`, id).Scan(&out.ID, &out.Name, &out.URLName, &out.Description, &out.Status, &out.OwnerType, &ownerID, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return Bouquet{}, err
	}
	if ownerID.Valid {
		v := ownerID.Int64
		out.OwnerID = &v
	}
	return out, nil
}

func (r *Repository) UpdateBouquet(ctx context.Context, item Bouquet) error {
	var ownerID any
	if item.OwnerID != nil && *item.OwnerID > 0 {
		ownerID = *item.OwnerID
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE bouquets
SET name = $2,
    url_name = $3,
    description = $4,
    status = $5,
    owner_type = $6,
    owner_id = $7,
    updated_at = NOW()
WHERE id = $1
`, item.ID, item.Name, item.URLName, item.Description, item.Status, item.OwnerType, ownerID)
	return err
}

func (r *Repository) DeleteBouquet(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM bouquets WHERE id = $1`, id)
	return err
}

func (r *Repository) ListBouquetCategoryIDs(ctx context.Context, bouquetID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT category_id
FROM bouquet_categories
WHERE bouquet_id = $1
ORDER BY id ASC
`, bouquetID)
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

func (r *Repository) ReplaceBouquetCategories(ctx context.Context, bouquetID int64, categoryIDs []int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM bouquet_categories WHERE bouquet_id = $1`, bouquetID); err != nil {
		return err
	}
	for _, categoryID := range categoryIDs {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO bouquet_categories (bouquet_id, category_id)
VALUES ($1, $2)
ON CONFLICT (bouquet_id, category_id) DO NOTHING
`, bouquetID, categoryID); err != nil {
			return err
		}
	}
	return tx.Commit()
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
