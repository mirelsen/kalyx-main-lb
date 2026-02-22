package storage

import (
	"context"
	"database/sql"
	"errors"

	"golang.org/x/crypto/bcrypt"
)

type AuthUser struct {
	ID              int64
	Role            string
	OwnerResellerID int64
	Status          string
}

func (r *Repository) AuthenticateUser(ctx context.Context, username, password string) (AuthUser, error) {
	var out AuthUser
	var pwHash string
	var owner sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT id, password_hash, role, owner_reseller_id, status
FROM users
WHERE username = $1
`, username).Scan(&out.ID, &pwHash, &out.Role, &owner, &out.Status)
	if err != nil {
		return AuthUser{}, err
	}
	if owner.Valid {
		out.OwnerResellerID = owner.Int64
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
INSERT INTO users (username, password_hash, role, owner_reseller_id, status)
VALUES ($1, $2, 'ADMIN', NULL, 'ACTIVE')
`, username, string(hash))
	return err
}
