package storage

import (
	"context"
	"database/sql"
	"errors"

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
