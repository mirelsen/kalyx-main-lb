package storage

import (
	"context"
	"fmt"
	"strings"
)

type LinePackageCatalogItem struct {
	PackageCode         string  `json:"package_code"`
	PackageName         string  `json:"package_name"`
	DurationHours       int     `json:"duration_hours"`
	MaxConnections      int     `json:"max_connections"`
	ConnectionIncrement int     `json:"connection_increment"`
	DefaultCredits      float64 `json:"default_credits"`
	AllowCreate         bool    `json:"allow_create"`
	AllowExtend         bool    `json:"allow_extend"`
	SortOrder           int     `json:"sort_order"`
	Active              bool    `json:"active"`
}

type UpsertLinePackageCatalogInput struct {
	PackageCode         string
	PackageName         string
	DurationHours       int
	MaxConnections      int
	ConnectionIncrement int
	DefaultCredits      float64
	AllowCreate         bool
	AllowExtend         bool
	SortOrder           int
	Active              bool
}

func (r *Repository) ListLinePackageCatalog(ctx context.Context, includeInactive bool) ([]LinePackageCatalogItem, error) {
	query := `
SELECT package_code, package_name, duration_hours, max_connections, connection_increment, default_credits::float8, allow_create, allow_extend, sort_order, active
FROM line_package_catalog
`
	if !includeInactive {
		query += "WHERE active = TRUE\n"
	}
	query += "ORDER BY sort_order ASC, package_name ASC, package_code ASC"
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]LinePackageCatalogItem, 0)
	for rows.Next() {
		var item LinePackageCatalogItem
		if err := rows.Scan(
			&item.PackageCode,
			&item.PackageName,
			&item.DurationHours,
			&item.MaxConnections,
			&item.ConnectionIncrement,
			&item.DefaultCredits,
			&item.AllowCreate,
			&item.AllowExtend,
			&item.SortOrder,
			&item.Active,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) GetLinePackageCatalogByCode(ctx context.Context, packageCode string) (LinePackageCatalogItem, error) {
	code := strings.TrimSpace(packageCode)
	if code == "" {
		return LinePackageCatalogItem{}, fmt.Errorf("invalid package code")
	}
	var item LinePackageCatalogItem
	err := r.db.QueryRowContext(ctx, `
SELECT package_code, package_name, duration_hours, max_connections, connection_increment, default_credits::float8, allow_create, allow_extend, sort_order, active
FROM line_package_catalog
WHERE package_code = $1
`, code).Scan(
		&item.PackageCode,
		&item.PackageName,
		&item.DurationHours,
		&item.MaxConnections,
		&item.ConnectionIncrement,
		&item.DefaultCredits,
		&item.AllowCreate,
		&item.AllowExtend,
		&item.SortOrder,
		&item.Active,
	)
	return item, err
}

func (r *Repository) UpsertLinePackageCatalog(ctx context.Context, in UpsertLinePackageCatalogInput) error {
	code := strings.TrimSpace(in.PackageCode)
	name := strings.TrimSpace(in.PackageName)
	if code == "" || name == "" {
		return fmt.Errorf("package code and name are required")
	}
	if in.DurationHours <= 0 && in.ConnectionIncrement <= 0 {
		return fmt.Errorf("duration_hours or connection_increment must be > 0")
	}
	if in.MaxConnections <= 0 {
		return fmt.Errorf("max_connections must be > 0")
	}
	if in.DefaultCredits < 0 {
		return fmt.Errorf("default_credits must be >= 0")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO line_package_catalog (
	package_code, package_name, duration_hours, max_connections, connection_increment, default_credits, allow_create, allow_extend, sort_order, active, updated_at
)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW())
ON CONFLICT (package_code) DO UPDATE
SET
	package_name = EXCLUDED.package_name,
	duration_hours = EXCLUDED.duration_hours,
	max_connections = EXCLUDED.max_connections,
	connection_increment = EXCLUDED.connection_increment,
	default_credits = EXCLUDED.default_credits,
	allow_create = EXCLUDED.allow_create,
	allow_extend = EXCLUDED.allow_extend,
	sort_order = EXCLUDED.sort_order,
	active = EXCLUDED.active,
	updated_at = NOW()
`, code, name, in.DurationHours, in.MaxConnections, in.ConnectionIncrement, in.DefaultCredits, in.AllowCreate, in.AllowExtend, in.SortOrder, in.Active)
	return err
}

func (r *Repository) DeleteLinePackageCatalog(ctx context.Context, packageCode string) error {
	code := strings.TrimSpace(packageCode)
	if code == "" {
		return fmt.Errorf("invalid package code")
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM line_package_catalog WHERE package_code = $1`, code); err != nil {
		return err
	}
	_, _ = r.db.ExecContext(ctx, `DELETE FROM reseller_package_overrides WHERE package_code = $1`, code)
	return nil
}
