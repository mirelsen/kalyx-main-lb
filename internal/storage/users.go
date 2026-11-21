package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"kalyx/internal/security"

	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

const singleAdminLockSQL = `SELECT pg_advisory_xact_lock(8726105401)`

var ErrAdminExists = errors.New("admin already exists")

type PanelPrincipal struct {
	ID              int64
	Username        string
	Role            string
	OwnerResellerID int64
	Status          string
	SessionVersion  int64
}

type AuthUser struct {
	ID              int64
	Username        string
	Role            string
	OwnerResellerID int64
	OwnerUserID     int64
	OwnerUsername   string
	Status          string
	SessionVersion  int64
}

type UserAccount struct {
	ID                      int64      `json:"id"`
	Username                string     `json:"username"`
	Role                    string     `json:"role"`
	OwnerResellerID         int64      `json:"owner_reseller_id"`
	OwnerUserID             int64      `json:"owner_user_id"`
	OwnerUsername           string     `json:"owner_username_cache"`
	Status                  string     `json:"status"`
	Credits                 float64    `json:"credits"`
	CreditExpirationEnabled bool       `json:"credit_expiration_enabled"`
	CreditExpireAt          *time.Time `json:"credit_expire_at,omitempty"`
	LinesCount              int        `json:"lines_count"`
}

func (r *Repository) AuthenticateUser(ctx context.Context, username, password string) (AuthUser, error) {
	var out AuthUser
	var pwHash string
	var owner sql.NullInt64
	var ownerUser sql.NullInt64
	var ownerUsername sql.NullString
	err := r.db.QueryRowContext(ctx, `
SELECT id, username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status, session_version
FROM users
WHERE username = $1
`, username).Scan(&out.ID, &out.Username, &pwHash, &out.Role, &owner, &ownerUser, &ownerUsername, &out.Status, &out.SessionVersion)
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
	if strings.HasPrefix(pwHash, "$6$") {
		if !security.VerifySHA512Crypt(password, pwHash) {
			return AuthUser{}, errors.New("invalid credentials")
		}
		return out, nil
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
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, singleAdminLockSQL); err != nil {
		return err
	}
	adminCount, err := countAdminUsers(ctx, tx)
	if err != nil {
		return err
	}
	var usernameTaken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username = $1)`, username).Scan(&usernameTaken); err != nil {
		return err
	}
	if !shouldCreateBootstrapAdmin(adminCount, usernameTaken) {
		return tx.Commit()
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO users (username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, 'ADMIN', NULL, NULL, '', 'ACTIVE')
`, username, string(hash)); err != nil {
		if isSingleAdminConstraint(err) {
			return nil
		}
		return err
	}
	return tx.Commit()
}

func shouldCreateBootstrapAdmin(existingAdmins int, usernameTaken bool) bool {
	return existingAdmins == 0 && !usernameTaken
}

func errIfAdminExists(existingAdmins int) error {
	if existingAdmins > 0 {
		return ErrAdminExists
	}
	return nil
}

func isSingleAdminConstraint(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return pgErr.ConstraintName == "users_single_admin" || strings.Contains(pgErr.Message, "users_single_admin")
}

type adminQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func countAdminUsers(ctx context.Context, q adminQueryer) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE UPPER(TRIM(role)) = 'ADMIN'`).Scan(&n)
	return n, err
}

func (r *Repository) GetPanelPrincipal(ctx context.Context, userID int64) (PanelPrincipal, error) {
	var out PanelPrincipal
	var owner sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT id, username, role, owner_reseller_id, status, session_version
FROM users
WHERE id = $1
`, userID).Scan(&out.ID, &out.Username, &out.Role, &owner, &out.Status, &out.SessionVersion)
	if err != nil {
		return PanelPrincipal{}, err
	}
	if owner.Valid {
		out.OwnerResellerID = owner.Int64
	}
	return out, nil
}

func (r *Repository) insertSoleAdmin(ctx context.Context, insertSQL string, args []any, out *UserAccount, ownerReseller, ownerUser *sql.NullInt64, ownerUserName *sql.NullString) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, singleAdminLockSQL); err != nil {
		return err
	}
	existing, err := countAdminUsers(ctx, tx)
	if err != nil {
		return err
	}
	if err := errIfAdminExists(existing); err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, insertSQL, args...).Scan(
		&out.ID, &out.Username, &out.Role, ownerReseller, ownerUser, ownerUserName, &out.Status,
	)
	if err != nil {
		if isSingleAdminConstraint(err) {
			return ErrAdminExists
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		if isSingleAdminConstraint(err) {
			return ErrAdminExists
		}
		return err
	}
	return nil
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
	rs.credit_expire_at,
	COALESCE((SELECT COUNT(*)::int FROM lines l WHERE l.owner_reseller_id = u.id), 0) AS lines_count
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
			&item.LinesCount,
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
	insertSQL := `
INSERT INTO users (username, password_hash, password_enc, enc_version, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, $3, 1, $4, $5, $5, COALESCE($6, ''), $7)
RETURNING id, username, role, owner_reseller_id, owner_user_id, owner_username_cache, status`
	args := []any{strings.TrimSpace(in.Username), string(hash), passwordEnc, role, owner, ownerUsername, status}
	if role == "ADMIN" {
		err = r.insertSoleAdmin(ctx, insertSQL, args, &out, &ownerReseller, &ownerUser, &ownerUserName)
	} else {
		err = r.db.QueryRowContext(ctx, insertSQL, args...).Scan(
			&out.ID, &out.Username, &out.Role, &ownerReseller, &ownerUser, &ownerUserName, &out.Status,
		)
	}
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
    enc_version = 1,
    session_version = session_version + 1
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
	_, err := r.db.ExecContext(ctx, `
UPDATE users
SET status = $2,
    session_version = CASE WHEN $2 <> 'ACTIVE' THEN session_version + 1 ELSE session_version END
WHERE id = $1
`, userID, status)
	return err
}

func deleteOwnedLinesAndClientUsers(ctx context.Context, tx *sql.Tx, ownerIDs []int64) error {
	if len(ownerIDs) == 0 {
		return nil
	}
	clientRows, err := tx.QueryContext(ctx, `
SELECT DISTINCT client_user_id
FROM lines
WHERE owner_reseller_id = ANY($1::bigint[])
  AND client_user_id IS NOT NULL
`, pqInt64Array(ownerIDs))
	if err != nil {
		return err
	}
	clientIDs := make([]int64, 0, 32)
	clientSeen := map[int64]bool{}
	for clientRows.Next() {
		var id sql.NullInt64
		if err := clientRows.Scan(&id); err != nil {
			_ = clientRows.Close()
			return err
		}
		if !id.Valid || id.Int64 <= 0 || clientSeen[id.Int64] {
			continue
		}
		clientSeen[id.Int64] = true
		clientIDs = append(clientIDs, id.Int64)
	}
	if err := clientRows.Err(); err != nil {
		_ = clientRows.Close()
		return err
	}
	_ = clientRows.Close()

	if _, err := tx.ExecContext(ctx, `
DELETE FROM lines
WHERE owner_reseller_id = ANY($1::bigint[])
`, pqInt64Array(ownerIDs)); err != nil {
		return err
	}
	if len(clientIDs) == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
DELETE FROM users
WHERE id = ANY($1::bigint[])
  AND UPPER(TRIM(role)) = 'CLIENT'
`, pqInt64Array(clientIDs))
	return err
}

func (r *Repository) DeleteManagedUser(ctx context.Context, userID int64) error {
	// Reseller delete: remove that reseller's lines, keep subresellers and reassign them to admin.
	// Subreseller delete: remove that subreseller's lines, then the subreseller.
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var role string
	if err := tx.QueryRowContext(ctx, `SELECT UPPER(TRIM(role)) FROM users WHERE id = $1`, userID).Scan(&role); err != nil {
		return err
	}
	if role == "ADMIN" {
		return fmt.Errorf("cannot delete admin")
	}
	if role != "RESELLER" && role != "SUBRESELLER" {
		return fmt.Errorf("unsupported user role")
	}

	if role == "RESELLER" {
		var adminID int64
		var adminName string
		if err := tx.QueryRowContext(ctx, `
SELECT id, username
FROM users
WHERE UPPER(TRIM(role)) = 'ADMIN'
ORDER BY id ASC
LIMIT 1
`).Scan(&adminID, &adminName); err != nil {
			return fmt.Errorf("admin owner not found")
		}
		if adminID <= 0 || adminID == userID {
			return fmt.Errorf("admin owner not found")
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE users
SET owner_user_id = $2,
    owner_reseller_id = $2,
    owner_username_cache = $3
WHERE id <> $1
  AND UPPER(TRIM(role)) = 'SUBRESELLER'
  AND (owner_user_id = $1 OR owner_reseller_id = $1)
`, userID, adminID, strings.TrimSpace(adminName)); err != nil {
			return err
		}
	}

	if err := deleteOwnedLinesAndClientUsers(ctx, tx, []int64{userID}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM users
WHERE id = $1
  AND UPPER(TRIM(role)) <> 'ADMIN'
`, userID); err != nil {
		return err
	}
	return tx.Commit()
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

type OrphanClientRelinkCandidate struct {
	UserID   int64  `json:"user_id"`
	LineID   int64  `json:"line_id"`
	Username string `json:"username"`
}

type OrphanClientCleanupReport struct {
	OrphansBefore            int                           `json:"orphans_before"`
	RelinkCandidates         int                           `json:"relink_candidates"`
	Relinked                 int                           `json:"relinked"`
	DeleteCandidates         int                           `json:"delete_candidates"`
	Deleted                  int                           `json:"deleted"`
	OrphansAfter             int                           `json:"orphans_after"`
	AmbiguousOrphanUsernames int                           `json:"ambiguous_orphan_usernames"`
	AmbiguousLineUsernames   int                           `json:"ambiguous_line_usernames"`
	RelinkedItems            []OrphanClientRelinkCandidate `json:"relinked_items"`
	DeletedUserIDs           []int64                       `json:"deleted_user_ids"`
}

type sqlRunner interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (r *Repository) PreviewOrphanClientCleanup(ctx context.Context) (OrphanClientCleanupReport, error) {
	return r.orphanClientCleanup(ctx, false)
}

func (r *Repository) ApplyOrphanClientCleanup(ctx context.Context) (OrphanClientCleanupReport, error) {
	return r.orphanClientCleanup(ctx, true)
}

func (r *Repository) orphanClientCleanup(ctx context.Context, apply bool) (OrphanClientCleanupReport, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return OrphanClientCleanupReport{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var report OrphanClientCleanupReport
	if report.OrphansBefore, err = countOrphanActiveClients(ctx, tx); err != nil {
		return OrphanClientCleanupReport{}, err
	}
	candidates, ambiguousOrphans, ambiguousLines, err := listOrphanClientRelinkCandidates(ctx, tx)
	if err != nil {
		return OrphanClientCleanupReport{}, err
	}
	report.AmbiguousOrphanUsernames = ambiguousOrphans
	report.AmbiguousLineUsernames = ambiguousLines
	report.RelinkCandidates = len(candidates)

	if apply {
		relinked := make([]OrphanClientRelinkCandidate, 0, len(candidates))
		for _, c := range candidates {
			res, execErr := tx.ExecContext(ctx, `
UPDATE lines
SET client_user_id = $2,
    updated_at = NOW()
WHERE id = $1
  AND client_user_id IS NULL
`, c.LineID, c.UserID)
			if execErr != nil {
				return OrphanClientCleanupReport{}, execErr
			}
			affected, _ := res.RowsAffected()
			if affected > 0 {
				relinked = append(relinked, c)
			}
		}
		report.RelinkedItems = relinked
		report.Relinked = len(relinked)

		orphansAfterRelink, listErr := listOrphanActiveClientIDs(ctx, tx)
		if listErr != nil {
			return OrphanClientCleanupReport{}, listErr
		}
		report.DeleteCandidates = len(orphansAfterRelink)
		report.DeletedUserIDs = make([]int64, 0, len(orphansAfterRelink))
		for _, orphanID := range orphansAfterRelink {
			res, execErr := tx.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, orphanID)
			if execErr != nil {
				return OrphanClientCleanupReport{}, execErr
			}
			affected, _ := res.RowsAffected()
			if affected > 0 {
				report.Deleted++
				report.DeletedUserIDs = append(report.DeletedUserIDs, orphanID)
			}
		}
		if report.OrphansAfter, err = countOrphanActiveClients(ctx, tx); err != nil {
			return OrphanClientCleanupReport{}, err
		}
	} else {
		report.RelinkedItems = candidates
		report.Relinked = len(candidates)
		predictedDelete := report.OrphansBefore - report.Relinked
		if predictedDelete < 0 {
			predictedDelete = 0
		}
		report.DeleteCandidates = predictedDelete
		report.Deleted = 0
		report.DeletedUserIDs = []int64{}
		report.OrphansAfter = 0
	}

	if err := tx.Commit(); err != nil {
		return OrphanClientCleanupReport{}, err
	}
	return report, nil
}

func countOrphanActiveClients(ctx context.Context, q sqlRunner) (int, error) {
	var count int
	err := q.QueryRowContext(ctx, `
SELECT COUNT(*)::int
FROM users u
LEFT JOIN lines l ON l.client_user_id = u.id
WHERE u.role = 'CLIENT'
  AND u.status = 'ACTIVE'
  AND l.id IS NULL
`).Scan(&count)
	if err != nil {
		return 0, err
	}
	if count < 0 {
		count = 0
	}
	return count, nil
}

func listOrphanActiveClientIDs(ctx context.Context, q sqlRunner) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `
SELECT u.id
FROM users u
LEFT JOIN lines l ON l.client_user_id = u.id
WHERE u.role = 'CLIENT'
  AND u.status = 'ACTIVE'
  AND l.id IS NULL
ORDER BY u.id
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
		out = append(out, id)
	}
	return out, rows.Err()
}

func listOrphanClientRelinkCandidates(ctx context.Context, q sqlRunner) ([]OrphanClientRelinkCandidate, int, int, error) {
	var ambiguousOrphans int
	if err := q.QueryRowContext(ctx, `
WITH orphan_users AS (
    SELECT u.username
    FROM users u
    LEFT JOIN lines l ON l.client_user_id = u.id
    WHERE u.role = 'CLIENT'
      AND u.status = 'ACTIVE'
      AND l.id IS NULL
)
SELECT COUNT(*)::int
FROM (
    SELECT username
    FROM orphan_users
    GROUP BY username
    HAVING COUNT(*) > 1
) dup
`).Scan(&ambiguousOrphans); err != nil {
		return nil, 0, 0, err
	}

	var ambiguousLines int
	if err := q.QueryRowContext(ctx, `
SELECT COUNT(*)::int
FROM (
    SELECT username
    FROM lines
    WHERE client_user_id IS NULL
    GROUP BY username
    HAVING COUNT(*) > 1
) dup
`).Scan(&ambiguousLines); err != nil {
		return nil, 0, 0, err
	}

	rows, err := q.QueryContext(ctx, `
WITH orphan_users AS (
    SELECT u.id, u.username
    FROM users u
    LEFT JOIN lines l ON l.client_user_id = u.id
    WHERE u.role = 'CLIENT'
      AND u.status = 'ACTIVE'
      AND l.id IS NULL
),
unique_orphans AS (
    SELECT MIN(id) AS user_id, username
    FROM orphan_users
    GROUP BY username
    HAVING COUNT(*) = 1
),
unique_lines AS (
    SELECT MIN(id) AS line_id, username
    FROM lines
    WHERE client_user_id IS NULL
    GROUP BY username
    HAVING COUNT(*) = 1
)
SELECT o.user_id, l.line_id, o.username
FROM unique_orphans o
JOIN unique_lines l ON l.username = o.username
ORDER BY o.user_id
`)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()

	out := make([]OrphanClientRelinkCandidate, 0)
	for rows.Next() {
		var item OrphanClientRelinkCandidate
		if err := rows.Scan(&item.UserID, &item.LineID, &item.Username); err != nil {
			return nil, 0, 0, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	return out, ambiguousOrphans, ambiguousLines, nil
}

func (r *Repository) GetUserIDByUsername(ctx context.Context, username string) (int64, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return 0, fmt.Errorf("username is required")
	}
	var id int64
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE username = $1`, username).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *Repository) GetFirstAdminUserID(ctx context.Context) (int64, error) {
	var id int64
	err := r.db.QueryRowContext(ctx, `SELECT id FROM users WHERE role = 'ADMIN' ORDER BY id ASC LIMIT 1`).Scan(&id)
	return id, err
}

func (r *Repository) ListExistingUsernames(ctx context.Context) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, username FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var username string
		if err := rows.Scan(&id, &username); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(username)] = id
	}
	return out, rows.Err()
}

func (r *Repository) ListExistingUserRoles(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT username, role FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var username, role string
		if err := rows.Scan(&username, &role); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(username)] = strings.ToUpper(strings.TrimSpace(role))
	}
	return out, rows.Err()
}

func (r *Repository) ConvertClientToPanelUser(ctx context.Context, userID int64, in ImportPanelUserInput) error {
	if userID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	role := strings.TrimSpace(strings.ToUpper(in.Role))
	if role != "RESELLER" && role != "SUBRESELLER" {
		return fmt.Errorf("invalid import role")
	}
	status := strings.TrimSpace(strings.ToUpper(in.Status))
	if status != "ACTIVE" && status != "SUSPENDED" {
		status = "ACTIVE"
	}
	var owner any = nil
	if in.OwnerUserID != nil && *in.OwnerUserID > 0 {
		owner = *in.OwnerUserID
	}
	res, err := r.db.ExecContext(ctx, `
UPDATE users
SET role = $2,
    password_hash = CASE WHEN NULLIF($3, '') IS NOT NULL THEN $3 ELSE password_hash END,
    password_enc = CASE WHEN NULLIF($4, '') IS NOT NULL THEN $4 ELSE password_enc END,
    enc_version = 1,
    owner_reseller_id = $5,
    owner_user_id = $5,
    owner_username_cache = $6,
    status = $7,
    updated_at = NOW()
WHERE id = $1 AND UPPER(TRIM(role)) = 'CLIENT'
`, userID, role, strings.TrimSpace(in.PasswordHash), strings.TrimSpace(in.PasswordEnc), owner, strings.TrimSpace(in.OwnerUsername), status)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("user is not a convertible CLIENT")
	}
	return nil
}

func (r *Repository) ReassignClientOwner(ctx context.Context, userID, ownerUserID int64) error {
	if userID <= 0 || ownerUserID <= 0 {
		return fmt.Errorf("invalid user id")
	}
	ownerUsername, err := r.GetUsernameByID(ctx, ownerUserID)
	if err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx, `
UPDATE users
SET owner_reseller_id = $2,
    owner_user_id = $2,
    owner_username_cache = $3,
    updated_at = NOW()
WHERE id = $1 AND UPPER(TRIM(role)) = 'CLIENT'
`, userID, ownerUserID, strings.TrimSpace(ownerUsername))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("user is not a CLIENT")
	}
	return nil
}

func (r *Repository) ListExistingLineUsernames(ctx context.Context) (map[string]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, username FROM lines`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var username string
		if err := rows.Scan(&id, &username); err != nil {
			return nil, err
		}
		out[strings.TrimSpace(username)] = id
	}
	return out, rows.Err()
}

type ImportPanelUserInput struct {
	Username      string
	PasswordHash  string
	PasswordEnc   string
	Role          string
	OwnerUserID   *int64
	OwnerUsername string
	Status        string
}

func (r *Repository) ImportPanelUser(ctx context.Context, in ImportPanelUserInput) (UserAccount, error) {
	role := strings.TrimSpace(strings.ToUpper(in.Role))
	if role != "RESELLER" && role != "SUBRESELLER" {
		return UserAccount{}, fmt.Errorf("invalid import role")
	}
	status := strings.TrimSpace(strings.ToUpper(in.Status))
	if status != "ACTIVE" && status != "SUSPENDED" {
		status = "ACTIVE"
	}
	if strings.TrimSpace(in.Username) == "" || strings.TrimSpace(in.PasswordHash) == "" {
		return UserAccount{}, fmt.Errorf("username and password hash are required")
	}
	var owner any = nil
	if in.OwnerUserID != nil && *in.OwnerUserID > 0 {
		owner = *in.OwnerUserID
	}
	ownerUsername := strings.TrimSpace(in.OwnerUsername)
	var out UserAccount
	var ownerReseller sql.NullInt64
	var ownerUser sql.NullInt64
	var ownerUserName sql.NullString
	err := r.db.QueryRowContext(ctx, `
INSERT INTO users (username, password_hash, password_enc, enc_version, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, $3, 1, $4, $5, $5, $6, $7)
RETURNING id, username, role, owner_reseller_id, owner_user_id, owner_username_cache, status
`, strings.TrimSpace(in.Username), in.PasswordHash, strings.TrimSpace(in.PasswordEnc), role, owner, ownerUsername, status).Scan(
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

func (r *Repository) CreateClientUserWithCost(ctx context.Context, ownerUserID int64, username, password string, cost int) (int64, error) {
	if ownerUserID <= 0 {
		return 0, errors.New("invalid owner user id")
	}
	if cost < bcrypt.MinCost {
		cost = bcrypt.MinCost
	}
	ownerUsername, err := r.GetUsernameByID(ctx, ownerUserID)
	if err != nil {
		return 0, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.db.QueryRowContext(ctx, `
INSERT INTO users (username, password_hash, role, owner_reseller_id, owner_user_id, owner_username_cache, status)
VALUES ($1, $2, 'CLIENT', $3, $3, $4, 'ACTIVE')
RETURNING id
`, username, string(hash), ownerUserID, ownerUsername).Scan(&id)
	return id, err
}
