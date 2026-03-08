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
	Notes                   *string
}

type ResellerPackageCredit struct {
	PackageCode    string  `json:"package_code"`
	PackageName    string  `json:"package_name"`
	DefaultCredits float64 `json:"default_credits"`
}

func resellerDefaultPackages() []ResellerPackageCredit {
	return []ResellerPackageCredit{
		{PackageCode: "full_24h", PackageName: "full", DefaultCredits: 1.00},
		{PackageCode: "full_2m", PackageName: "full 2 luni", DefaultCredits: 2.00},
		{PackageCode: "full_3m", PackageName: "full 3 luni", DefaultCredits: 3.00},
		{PackageCode: "full_6m", PackageName: "full 6 luni", DefaultCredits: 5.00},
		{PackageCode: "full_1y", PackageName: "full 1 an", DefaultCredits: 10.00},
		{PackageCode: "full_1m_2conn", PackageName: "1luna+2conex", DefaultCredits: 1.50},
		{PackageCode: "full_6m_2conn", PackageName: "6luni+2conex", DefaultCredits: 6.00},
		{PackageCode: "full_6m_3conn", PackageName: "6luni+3conex", DefaultCredits: 7.00},
		{PackageCode: "full_1y_2conn", PackageName: "1an+2conex", DefaultCredits: 12.00},
		{PackageCode: "add_1conn", PackageName: "+ 1 conex", DefaultCredits: 0.50},
		{PackageCode: "add_2conn", PackageName: "+2Conex(1 CREDIT)", DefaultCredits: 1.00},
		{PackageCode: "full_1y_3conn", PackageName: "1 an -3conex/luni", DefaultCredits: 12.00},
	}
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
	// Normalize legacy code full_1m -> full_24h for existing installs.
	if _, err := r.db.ExecContext(ctx, `
DELETE FROM reseller_package_overrides
WHERE user_id = $1
  AND package_code = 'full_1m'
  AND EXISTS (
    SELECT 1
    FROM reseller_package_overrides s
    WHERE s.user_id = $1 AND s.package_code = 'full_24h'
  )
`, userID); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `
UPDATE reseller_package_overrides
SET package_code = 'full_24h', package_name = 'full', updated_at = NOW()
WHERE user_id = $1
  AND package_code = 'full_1m'
  AND NOT EXISTS (
    SELECT 1
    FROM reseller_package_overrides s
    WHERE s.user_id = $1 AND s.package_code = 'full_24h'
  )
`, userID); err != nil {
		return err
	}
	for _, item := range resellerDefaultPackages() {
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
SELECT user_id, email, member_group, reseller_dns, verified, credit_expiration_enabled, credit_expire_at, package_override_enabled, notes, updated_at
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
	notes = COALESCE($9, notes),
	updated_at = NOW()
WHERE user_id = $1
`, userID, in.Email, in.MemberGroup, in.ResellerDNS, in.Verified, in.CreditExpirationEnabled, in.CreditExpireAt, in.PackageOverrideEnabled, in.Notes)
	return err
}

func (r *Repository) ListResellerPackageCredits(ctx context.Context, userID int64) ([]ResellerPackageCredit, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("invalid user id")
	}
	_ = r.EnsureResellerPackageDefaults(ctx, userID)
	rows, err := r.db.QueryContext(ctx, `
SELECT package_code, package_name, default_credits::float8, override_credits::float8
FROM reseller_package_overrides
WHERE user_id = $1
ORDER BY id ASC
`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ResellerPackageCredit{}
	for rows.Next() {
		var item ResellerPackageCredit
		var override sql.NullFloat64
		if err := rows.Scan(&item.PackageCode, &item.PackageName, &item.DefaultCredits, &override); err != nil {
			return nil, err
		}
		// When override exists, expose effective price in the same column.
		if override.Valid && override.Float64 > 0 {
			item.DefaultCredits = override.Float64
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertResellerPackageCredit(ctx context.Context, userID int64, packageCode string, credits float64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if packageCode == "" {
		return fmt.Errorf("invalid package code")
	}
	_ = r.EnsureResellerPackageDefaults(ctx, userID)
	if credits <= 0 {
		return fmt.Errorf("credits must be > 0")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE reseller_package_overrides
SET default_credits = $3, override_credits = NULL, updated_at = NOW()
WHERE user_id = $1 AND package_code = $2
`, userID, packageCode, credits)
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
		if code == "full_24h" {
			legacyErr := r.db.QueryRowContext(ctx, `
SELECT COALESCE(override_credits, default_credits)::float8
FROM reseller_package_overrides
WHERE user_id = $1 AND package_code = 'full_1m'
`, userID).Scan(&out)
			if legacyErr == nil {
				return out, nil
			}
		}
		return r.GetLinePrice(ctx, userID)
	}
	return out, err
}
