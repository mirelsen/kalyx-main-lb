package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type ResellerSettings struct {
	UserID                  int64      `json:"user_id"`
	Email                   string     `json:"email"`
	MemberGroup             string     `json:"member_group"`
	ResellerDNS             string     `json:"reseller_dns"`
	Verified                bool       `json:"verified"`
	CreditExpirationEnabled bool       `json:"credit_expiration_enabled"`
	CreditExpireAt          *time.Time `json:"credit_expire_at,omitempty"`
	PackageOverrideEnabled  bool       `json:"package_override_enabled"`
	AllowMainPlaylistDNS    bool       `json:"allow_main_playlist_dns"`
	Notes                   string     `json:"notes"`
	UpdatedAt               time.Time  `json:"updated_at"`
}

type UpdateResellerSettingsInput struct {
	Email                   *string
	MemberGroup             *string
	ResellerDNS             *string
	Verified                *bool
	CreditExpirationEnabled *bool
	CreditExpireAt          *time.Time
	PackageOverrideEnabled  *bool
	AllowMainPlaylistDNS    *bool
	Notes                   *string
}

type ResellerPackageCredit struct {
	PackageCode         string   `json:"package_code"`
	PackageName         string   `json:"package_name"`
	DefaultCredits      float64  `json:"default_credits"`
	OverrideCredits     *float64 `json:"override_credits,omitempty"`
	DurationHours       int      `json:"duration_hours"`
	MaxConnections      int      `json:"max_connections"`
	ConnectionIncrement int      `json:"connection_increment"`
	AllowCreate         bool     `json:"allow_create"`
	AllowExtend         bool     `json:"allow_extend"`
}

func (r *Repository) EnsureResellerSettings(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO reseller_settings (user_id)
VALUES ($1)
ON CONFLICT (user_id) DO NOTHING
`, userID)
	return err
}

func (r *Repository) EnsureResellerPackageDefaults(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	catalog, err := r.ListLinePackageCatalog(ctx, false)
	if err != nil {
		return err
	}
	for _, item := range catalog {
		_, err := r.db.ExecContext(ctx, `
INSERT INTO reseller_package_overrides (user_id, package_code, package_name, default_credits)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, package_code) DO UPDATE
SET package_name = EXCLUDED.package_name,
    default_credits = EXCLUDED.default_credits,
    updated_at = NOW()
`, userID, item.PackageCode, item.PackageName, item.DefaultCredits)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) GetResellerSettings(ctx context.Context, userID int64) (ResellerSettings, error) {
	if userID <= 0 {
		return ResellerSettings{}, fmt.Errorf("invalid user id")
	}
	_ = r.EnsureResellerSettings(ctx, userID)
	var out ResellerSettings
	var creditExpireAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT user_id, email, member_group, reseller_dns, verified, credit_expiration_enabled, credit_expire_at, package_override_enabled, allow_main_playlist_dns, notes, updated_at
FROM reseller_settings
WHERE user_id = $1
`, userID).Scan(
		&out.UserID,
		&out.Email,
		&out.MemberGroup,
		&out.ResellerDNS,
		&out.Verified,
		&out.CreditExpirationEnabled,
		&creditExpireAt,
		&out.PackageOverrideEnabled,
		&out.AllowMainPlaylistDNS,
		&out.Notes,
		&out.UpdatedAt,
	)
	if err != nil {
		return ResellerSettings{}, err
	}
	if creditExpireAt.Valid {
		t := creditExpireAt.Time
		out.CreditExpireAt = &t
	}
	return out, nil
}

func (r *Repository) UpdateResellerSettings(ctx context.Context, userID int64, in UpdateResellerSettingsInput) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	_ = r.EnsureResellerSettings(ctx, userID)
	_, err := r.db.ExecContext(ctx, `
UPDATE reseller_settings
SET
	email = COALESCE($2, email),
	member_group = COALESCE($3, member_group),
	reseller_dns = COALESCE($4, reseller_dns),
	verified = COALESCE($5, verified),
	credit_expiration_enabled = COALESCE($6, credit_expiration_enabled),
	credit_expire_at = CASE
		WHEN $6 = TRUE THEN COALESCE($7, credit_expire_at)
		WHEN $6 = FALSE THEN NULL
		ELSE COALESCE($7, credit_expire_at)
	END,
	package_override_enabled = COALESCE($8, package_override_enabled),
	allow_main_playlist_dns = COALESCE($9, allow_main_playlist_dns),
	notes = COALESCE($10, notes),
	updated_at = NOW()
WHERE user_id = $1
`, userID, in.Email, in.MemberGroup, in.ResellerDNS, in.Verified, in.CreditExpirationEnabled, in.CreditExpireAt, in.PackageOverrideEnabled, in.AllowMainPlaylistDNS, in.Notes)
	return err
}

func (r *Repository) ListResellerPackageCredits(ctx context.Context, userID int64) ([]ResellerPackageCredit, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("invalid user id")
	}
	_ = r.EnsureResellerPackageDefaults(ctx, userID)
	rows, err := r.db.QueryContext(ctx, `
SELECT
    o.package_code,
    COALESCE(c.package_name, o.package_name) AS package_name,
    COALESCE(c.default_credits, o.default_credits)::float8 AS default_credits,
    o.override_credits::float8,
    COALESCE(c.duration_hours, 0) AS duration_hours,
    COALESCE(c.max_connections, 1) AS max_connections,
    COALESCE(c.connection_increment, 0) AS connection_increment,
    COALESCE(c.allow_create, TRUE) AS allow_create,
    COALESCE(c.allow_extend, TRUE) AS allow_extend
FROM reseller_package_overrides o
LEFT JOIN line_package_catalog c ON c.package_code = o.package_code
WHERE o.user_id = $1
  AND (c.active IS NULL OR c.active = TRUE)
ORDER BY COALESCE(c.sort_order, 1000) ASC, o.id ASC
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResellerPackageCredit{}
	for rows.Next() {
		var item ResellerPackageCredit
		var override sql.NullFloat64
		if err := rows.Scan(
			&item.PackageCode,
			&item.PackageName,
			&item.DefaultCredits,
			&override,
			&item.DurationHours,
			&item.MaxConnections,
			&item.ConnectionIncrement,
			&item.AllowCreate,
			&item.AllowExtend,
		); err != nil {
			return nil, err
		}
		if override.Valid {
			v := override.Float64
			item.OverrideCredits = &v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertResellerPackageOverride(ctx context.Context, userID int64, packageCode string, overrideCredits *float64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if packageCode == "" {
		return fmt.Errorf("invalid package code")
	}
	_ = r.EnsureResellerPackageDefaults(ctx, userID)
	if overrideCredits != nil && *overrideCredits <= 0 {
		return fmt.Errorf("override credits must be > 0")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE reseller_package_overrides
SET override_credits = $3, updated_at = NOW()
WHERE user_id = $1 AND package_code = $2
`, userID, packageCode, overrideCredits)
	return err
}

func (r *Repository) GetLinePackagePrice(ctx context.Context, userID int64, packageCode string) (float64, error) {
	if userID <= 0 {
		return 0, fmt.Errorf("invalid user id")
	}
	code := packageCode
	if code == "" {
		return r.GetLinePrice(ctx, userID)
	}
	_ = r.EnsureResellerPackageDefaults(ctx, userID)
	var out float64
	err := r.db.QueryRowContext(ctx, `
SELECT COALESCE(override_credits, default_credits)::float8
FROM reseller_package_overrides
WHERE user_id = $1 AND package_code = $2
`, userID, code).Scan(&out)
	if err == sql.ErrNoRows {
		return r.GetLinePrice(ctx, userID)
	}
	return out, err
}
