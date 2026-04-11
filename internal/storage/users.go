package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"kalyx/internal/security"

	"golang.org/x/crypto/bcrypt"
)

type AuthUser struct {
	ID              int64
	Username        string
	Role            string
	OwnerResellerID int64
	OwnerUserID     int64
	OwnerUsername   string
	Status          string
}

type UserAccount struct {
	ID              int64  `json:"id"`
	Username        string `json:"username"`
	Role            string `json:"role"`
	OwnerResellerID int64  `json:"owner_reseller_id"`
	OwnerUserID     int64  `json:"owner_user_id"`
	OwnerUsername   string `json:"owner_username_cache"`
	Status          string `json:"status"`
	Credits         float64    `json:"credits"`
	CreditExpirationEnabled bool       `json:"credit_expiration_enabled"`
	CreditExpireAt          *time.Time `json:"credit_expire_at,omitempty"`
}

func (r *Repository) AuthenticateUser(ctx context.Context, username, password string) (AuthUser, error) {
	var out AuthUser
	var pwHash string
	var owner sql.NullInt64
	var ownerUser sql.NullInt64
	var ownerUsername sql.NullString
	err := r.db.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status
FROM users
WHERE username = $1
`, username).Scan(&out.ID, &out.Username, &pwHash, &out.Role, &owner, &ownerUser, &ownerUsername, &out.Status)
	if err != nil {
		return AuthUser{}, err
	}
	if owner.Valid {
		out.OwnerResellerID = owner.Int64
	}
	if ownerUser.Valid {
		out.OwnerUserID = ownerUser.Int64
	}
	if ownerUsername.Valid {
		out.OwnerUsername = ownerUsername.String
	}
	if out.Status != "" && out.Status != "ACTIVE" {
		return AuthUser{}, errors.New("user inactive")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(pwHash), []byte(password)); err != nil {
		return AuthUser{}, errors.New("invalid credentials")
	}
	return out, nil
}

func (r *Repository) EnsureAdmin(ctx context.Context, username, password string) error {
	if username == "" || password == "" {
		return nil
	}
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username = $1)`, username).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO users (username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, 'ADMIN', NULL, NULL, '', 'ACTIVE')
`, username, string(hash))
	return err
}

func (r *Repository) TouchUserLogin(ctx context.Context, userID int64, ip string) error {
	if userID <= 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE users
SET last_login_at = NOW(),
    last_ip = NULLIF($2, '')::inet
WHERE id = $1
`, userID, ip)
	return err
}

func (r *Repository) GetUserRole(ctx context.Context, userID int64) (string, error) {
	var role string
	err := r.db.QueryRowContext(ctx, `SELECT role FROM users WHERE id = $1`, userID).Scan(&role)
	return role, err
}

func (r *Repository) GetUsernameByID(ctx context.Context, userID int64) (string, error) {
	var username string
	err := r.db.QueryRowContext(ctx, `SELECT username FROM users WHERE id = $1`, userID).Scan(&username)
	return username, err
}

func (r *Repository) CountUsers(ctx context.Context) (int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*)::int FROM users`).Scan(&total); err != nil {
		return 0, err
	}
	if total < 0 {
		total = 0
	}
	return total, nil
}

func (r *Repository) CountPanelUsers(ctx context.Context) (int, error) {
	var total int
	if err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*)::int
FROM users
WHERE role IN ('CLIENT', 'RESELLER', 'SUBRESELLER')
`).Scan(&total); err != nil {
		return 0, err
	}
	if total < 0 {
		total = 0
	}
	return total, nil
}

func (r *Repository) CreateClientUser(ctx context.Context, ownerUserID int64, username, password string) (int64, error) {
	if ownerUserID <= 0 {
		return 0, errors.New("invalid owner user id")
	}
	ownerUsername, err := r.GetUsernameByID(ctx, ownerUserID)
	if err != nil {
		return 0, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.db.QueryRowContext(ctx, `
INSERT INTO users (username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, 'CLIENT', $3, $3, $4, 'ACTIVE')
RETURNING id
`, username, string(hash), ownerUserID, ownerUsername).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *Repository) GetUserByID(ctx context.Context, userID int64) (UserAccount, error) {
	var out UserAccount
	var ownerReseller sql.NullInt64
	var ownerUser sql.NullInt64
	var ownerUsername sql.NullString
	err := r.db.QueryRowContext(ctx, `
SELECT id, username, role, owner_reseller_id, owner_user_id, owner_username_cache, status
FROM users
WHERE id = $1
`, userID).Scan(&out.ID, &out.Username, &out.Role, &ownerReseller, &ownerUser, &ownerUsername, &out.Status)
	if err != nil {
		return UserAccount{}, err
	}
	if ownerReseller.Valid {
		out.OwnerResellerID = ownerReseller.Int64
	}
	if ownerUser.Valid {
		out.OwnerUserID = ownerUser.Int64
	}
	if ownerUsername.Valid {
		out.OwnerUsername = ownerUsername.String
	}
	return out, nil
}

type CreateUserInput struct {
	Username      string
	Password      string
	Role          string
	OwnerUserID   *int64
	OwnerUsername string
	Status        string
}

type UpdateUserInput struct {
	Status *string
}

func (r *Repository) ListUsers(ctx context.Context, role *string, ownerUserID *int64, limit int) ([]UserAccount, error) {
	if limit <= 0 {
		limit = 300
	}
	if limit > 2000 {
		limit = 2000
	}
	query := `
SELECT
	u.id,
	u.username,
	u.role,
	u.owner_reseller_id,
	u.owner_user_id,
	u.owner_username_cache,
	u.status,
	COALESCE(uc.balance, 0)::float8 AS credits,
	COALESCE(rs.credit_expiration_enabled, FALSE) AS credit_expiration_enabled,
	rs.credit_expire_at
FROM users u
LEFT JOIN user_credits uc ON uc.user_id = u.id
LEFT JOIN reseller_settings rs ON rs.user_id = u.id
WHERE 1=1
`
	args := []any{}
	if role != nil && strings.TrimSpace(*role) != "" {
		query += fmt.Sprintf(" AND u.role = $%d", len(args)+1)
		args = append(args, strings.TrimSpace(strings.ToUpper(*role)))
	}
	if ownerUserID != nil && *ownerUserID > 0 {
		query += fmt.Sprintf(" AND u.owner_user_id = $%d", len(args)+1)
		args = append(args, *ownerUserID)
	}
	query += " ORDER BY u.id DESC"
	query += fmt.Sprintf(" LIMIT %d", limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UserAccount, 0, limit)
	for rows.Next() {
		var item UserAccount
		var ownerReseller sql.NullInt64
		var ownerUser sql.NullInt64
		var ownerUsername sql.NullString
		var creditExpireAt sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.Username,
			&item.Role,
			&ownerReseller,
			&ownerUser,
			&ownerUsername,
			&item.Status,
			&item.Credits,
			&item.CreditExpirationEnabled,
			&creditExpireAt,
		); err != nil {
			return nil, err
		}
		if ownerReseller.Valid {
			item.OwnerResellerID = ownerReseller.Int64
		}
		if ownerUser.Valid {
			item.OwnerUserID = ownerUser.Int64
		}
		if ownerUsername.Valid {
			item.OwnerUsername = ownerUsername.String
		}
		if creditExpireAt.Valid {
			t := creditExpireAt.Time
			item.CreditExpireAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) ListKnownLoginIPsByRoles(ctx context.Context, roles []string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 5000
	}
	if limit > 20000 {
		limit = 20000
	}
	cleanRoles := make([]string, 0, len(roles))
	for _, role := range roles {
		norm := strings.TrimSpace(strings.ToUpper(role))
		if norm == "" {
			continue
		}
		cleanRoles = append(cleanRoles, norm)
	}
	if len(cleanRoles) == 0 {
		return []string{}, nil
	}
	query := `
SELECT DISTINCT host(u.last_ip)
FROM users u
WHERE u.last_ip IS NOT NULL
  AND u.last_login_at IS NOT NULL
  AND u.status = 'ACTIVE'
  AND u.role = ANY($1::text[])
ORDER BY host(u.last_ip) ASC
LIMIT $2
`
	rows, err := r.db.QueryContext(ctx, query, cleanRoles, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0, 256)
	for rows.Next() {
		var ip sql.NullString
		if err := rows.Scan(&ip); err != nil {
			return nil, err
		}
		if ip.Valid && strings.TrimSpace(ip.String) != "" {
			out = append(out, strings.TrimSpace(ip.String))
		}
	}
	return out, rows.Err()
}

func (r *Repository) CreateManagedUser(ctx context.Context, in CreateUserInput, encKey string) (UserAccount, error) {
	role := strings.TrimSpace(strings.ToUpper(in.Role))
	if role != "ADMIN" && role != "RESELLER" && role != "SUBRESELLER" && role != "CLIENT" {
		return UserAccount{}, fmt.Errorf("invalid role")
	}
	if strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.Password) == "" {
		return UserAccount{}, fmt.Errorf("username and password are required")
	}
	status := strings.TrimSpace(strings.ToUpper(in.Status))
	if status == "" {
		status = "ACTIVE"
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return UserAccount{}, err
	}
	passwordEnc, err := security.EncryptString(in.Password, encKey)
	if err != nil {
		return UserAccount{}, err
	}
	var owner any = nil
	if in.OwnerUserID != nil && *in.OwnerUserID > 0 {
		owner = *in.OwnerUserID
	}
	var ownerUsername any = nil
	if strings.TrimSpace(in.OwnerUsername) != "" {
		ownerUsername = strings.TrimSpace(in.OwnerUsername)
	}
	var out UserAccount
	var ownerReseller sql.NullInt64
	var ownerUser sql.NullInt64
	var ownerUserName sql.NullString
	err = r.db.QueryRowContext(ctx, `
INSERT INTO users (username, password_hash, password_enc, enc_version, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, $3, 1, $4, $5, $5, COALESCE($6, ''), $7)
RETURNING id, username, role, owner_reseller_id, owner_user_id, owner_username_cache, status
`, strings.TrimSpace(in.Username), string(hash), passwordEnc, role, owner, ownerUsername, status).Scan(
		&out.ID, &out.Username, &out.Role, &ownerReseller, &ownerUser, &ownerUserName, &out.Status,
	)
	if err != nil {
		return UserAccount{}, err
	}
	if ownerReseller.Valid {
		out.OwnerResellerID = ownerReseller.Int64
	}
	if ownerUser.Valid {
		out.OwnerUserID = ownerUser.Int64
	}
	if ownerUserName.Valid {
		out.OwnerUsername = ownerUserName.String
	}
	return out, nil
}

func (r *Repository) GetManagedUserPassword(ctx context.Context, userID int64, encKey string) (string, error) {
	if userID <= 0 {
		return "", fmt.Errorf("invalid user id")
	}
	var payload string
	if err := r.db.QueryRowContext(ctx, `
SELECT password_enc FROM users WHERE id = $1
`, userID).Scan(&payload); err != nil {
		return "", err
	}
	if strings.TrimSpace(payload) == "" {
		return "", fmt.Errorf("password not available for this user")
	}
	return security.DecryptString(payload, encKey)
}

func (r *Repository) SetManagedUserPassword(ctx context.Context, userID int64, password string, encKey string) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if strings.TrimSpace(password) == "" {
		return fmt.Errorf("password is required")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	passwordEnc, err := security.EncryptString(password, encKey)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
UPDATE users
SET password_hash = $2,
    password_enc = $3,
    enc_version = 1
WHERE id = $1
`, userID, string(hash), passwordEnc)
	return err
}

func (r *Repository) UpdateManagedUser(ctx context.Context, userID int64, in UpdateUserInput) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	if in.Status == nil {
		return nil
	}
	status := strings.TrimSpace(strings.ToUpper(*in.Status))
	if status != "ACTIVE" && status != "SUSPENDED" {
		return fmt.Errorf("invalid status")
	}
	_, err := r.db.ExecContext(ctx, `UPDATE users SET status = $2 WHERE id = $1`, userID, status)
	return err
}

func (r *Repository) DeleteManagedUser(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	return err
}

func (r *Repository) ListSubresellerIDsByOwner(ctx context.Context, ownerUserID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id
FROM users
WHERE role = 'SUBRESELLER' AND owner_user_id = $1
ORDER BY id
`, ownerUserID)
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
