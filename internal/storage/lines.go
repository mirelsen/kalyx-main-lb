package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"time"

	"kalyx/internal/security"

	"golang.org/x/crypto/bcrypt"
)

type Line struct {
	ID              int64      `json:"id"`
	OwnerResellerID int64      `json:"owner_reseller_id"`
	Username        string     `json:"username"`
	Status          string     `json:"status"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	MaxConnections  int        `json:"max_connections"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type CreateLineInput struct {
	OwnerResellerID int64
	Username        string
	Password        string
	ExpiresAt       *time.Time
	MaxConnections  int
}

type UpdateLineInput struct {
	Status         *string
	ExpiresAt      *time.Time
	MaxConnections *int
}

type Repository struct {
	db *sql.DB
}

type LineCapacityMetrics struct {
	ActiveLines int `json:"active_lines"`
	SlotsUsed   int `json:"slots_used"`
	SlotsTotal  int `json:"slots_total"`
}

type LineStatusCounts struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) GetLineCapacityMetrics(ctx context.Context) (LineCapacityMetrics, error) {
	var m LineCapacityMetrics
	err := r.db.QueryRowContext(ctx, `
SELECT
    COUNT(*) FILTER (WHERE status = 'ACTIVE')::int AS active_lines,
    COUNT(*) FILTER (WHERE status = 'ACTIVE')::int AS slots_used,
    COALESCE(SUM(max_connections), 0)::int AS slots_total
FROM lines
`).Scan(&m.ActiveLines, &m.SlotsUsed, &m.SlotsTotal)
	if err != nil {
		return LineCapacityMetrics{}, err
	}
	return m, nil
}

func (r *Repository) ListLines(ctx context.Context, ownerResellerID *int64) ([]Line, error) {
	query := `
SELECT id, owner_reseller_id, username, status, expires_at, max_connections, created_at, updated_at
FROM lines
`
	args := []any{}
	if ownerResellerID != nil {
		query += " WHERE owner_reseller_id = $1"
		args = append(args, *ownerResellerID)
	}
	query += " ORDER BY id DESC LIMIT 200"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Line
	for rows.Next() {
		var ln Line
		var expiresAt sql.NullTime
		if err := rows.Scan(
			&ln.ID,
			&ln.OwnerResellerID,
			&ln.Username,
			&ln.Status,
			&expiresAt,
			&ln.MaxConnections,
			&ln.CreatedAt,
			&ln.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if expiresAt.Valid {
			t := expiresAt.Time
			ln.ExpiresAt = &t
		}
		out = append(out, ln)
	}
	return out, rows.Err()
}

func (r *Repository) GetLineStatusCounts(ctx context.Context) (LineStatusCounts, error) {
	var out LineStatusCounts
	err := r.db.QueryRowContext(ctx, `
SELECT
	COUNT(*)::int AS total,
	COUNT(*) FILTER (WHERE status = 'ACTIVE')::int AS online
FROM lines
`).Scan(&out.Total, &out.Online)
	if err != nil {
		return LineStatusCounts{}, err
	}
	out.Offline = out.Total - out.Online
	if out.Offline < 0 {
		out.Offline = 0
	}
	return out, nil
}

func (r *Repository) CreateLine(ctx context.Context, in CreateLineInput, encKey string) (Line, string, error) {
	if in.MaxConnections <= 0 {
		in.MaxConnections = 1
	}
	pwHash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return Line{}, "", err
	}
	pwEnc, err := security.EncryptString(in.Password, encKey)
	if err != nil {
		return Line{}, "", err
	}

	var expiresAt any
	if in.ExpiresAt != nil {
		expiresAt = *in.ExpiresAt
	}

	var line Line
	var createdExpires sql.NullTime
	err = r.db.QueryRowContext(ctx, `
INSERT INTO lines (owner_reseller_id, username, password_hash, password_enc, enc_version, status, expires_at, max_connections)
VALUES ($1, $2, $3, $4, 1, 'ACTIVE', $5, $6)
RETURNING id, owner_reseller_id, username, status, expires_at, max_connections, created_at, updated_at
`,
		in.OwnerResellerID, in.Username, string(pwHash), pwEnc, expiresAt, in.MaxConnections,
	).Scan(
		&line.ID,
		&line.OwnerResellerID,
		&line.Username,
		&line.Status,
		&createdExpires,
		&line.MaxConnections,
		&line.CreatedAt,
		&line.UpdatedAt,
	)
	if err != nil {
		return Line{}, "", err
	}
	if createdExpires.Valid {
		t := createdExpires.Time
		line.ExpiresAt = &t
	}

	playlistKey, err := randomURLSafeToken(24)
	if err != nil {
		return Line{}, "", err
	}
	keyHash := security.SHA256Hex(playlistKey)

	if _, err := r.db.ExecContext(ctx, `
INSERT INTO playlist_keys (line_id, key_hash, status)
VALUES ($1, $2, 'ACTIVE')
`, line.ID, keyHash); err != nil {
		return Line{}, "", err
	}

	return line, playlistKey, nil
}

func (r *Repository) UpdateLine(ctx context.Context, lineID int64, in UpdateLineInput) error {
	if in.Status == nil && in.ExpiresAt == nil && in.MaxConnections == nil {
		return nil
	}

	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET
    status = COALESCE($2, status),
    expires_at = COALESCE($3, expires_at),
    max_connections = COALESCE($4, max_connections),
    updated_at = NOW()
WHERE id = $1
`, lineID, in.Status, in.ExpiresAt, in.MaxConnections)
	return err
}

func (r *Repository) DisableLine(ctx context.Context, lineID int64) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET status = 'SUSPENDED', updated_at = NOW()
WHERE id = $1
`, lineID)
	return err
}

func (r *Repository) DeleteLine(ctx context.Context, lineID int64) error {
	_, err := r.db.ExecContext(ctx, `
DELETE FROM lines
WHERE id = $1
`, lineID)
	return err
}

func (r *Repository) GetLineOwner(ctx context.Context, lineID int64) (int64, error) {
	var owner int64
	err := r.db.QueryRowContext(ctx, `SELECT owner_reseller_id FROM lines WHERE id = $1`, lineID).Scan(&owner)
	return owner, err
}

func (r *Repository) ExtendLine(ctx context.Context, lineID int64, months int, test24h bool) error {
	if test24h {
		_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET expires_at = LEAST(
	COALESCE(GREATEST(expires_at, NOW()), NOW()) + INTERVAL '24 hours',
	NOW() + INTERVAL '365 days'
), updated_at = NOW()
WHERE id = $1
`, lineID)
		return err
	}

	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET expires_at = LEAST(
	COALESCE(GREATEST(expires_at, NOW()), NOW()) + make_interval(months => $2),
	NOW() + INTERVAL '365 days'
), updated_at = NOW()
WHERE id = $1
`, lineID, months)
	return err
}

func (r *Repository) GetLinePassword(ctx context.Context, lineID int64, encKey string) (string, error) {
	var payload string
	if err := r.db.QueryRowContext(ctx, `
SELECT password_enc FROM lines WHERE id = $1
`, lineID).Scan(&payload); err != nil {
		return "", err
	}
	return security.DecryptString(payload, encKey)
}

func (r *Repository) InsertAudit(ctx context.Context, actorUserID int64, action, targetType string, targetID int64, ip, userAgent string) error {
	metadata := fmt.Sprintf(`{"target_id":"%d"}`, targetID)
	_, err := r.db.ExecContext(ctx, `
INSERT INTO audit_logs (actor_user_id, action, target_type, target_id, ip, user_agent, metadata)
VALUES ($1, $2, $3, $4, NULLIF($5, '')::inet, $6, $7::jsonb)
`, actorUserID, action, targetType, fmt.Sprintf("%d", targetID), ip, userAgent, metadata)
	return err
}

func (r *Repository) ValidateLineCredentials(ctx context.Context, username, password string) (Line, error) {
	var line Line
	var pwHash string
	var expiresAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT id, owner_reseller_id, username, password_hash, status, expires_at, max_connections, created_at, updated_at
FROM lines
WHERE username = $1
`, username).Scan(
		&line.ID,
		&line.OwnerResellerID,
		&line.Username,
		&pwHash,
		&line.Status,
		&expiresAt,
		&line.MaxConnections,
		&line.CreatedAt,
		&line.UpdatedAt,
	)
	if err != nil {
		return Line{}, err
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		line.ExpiresAt = &t
	}

	if err := bcrypt.CompareHashAndPassword([]byte(pwHash), []byte(password)); err != nil {
		return Line{}, fmt.Errorf("invalid credentials")
	}
	if line.Status != "ACTIVE" {
		return Line{}, fmt.Errorf("line not active")
	}
	if line.ExpiresAt != nil && time.Now().After(*line.ExpiresAt) {
		return Line{}, fmt.Errorf("line expired")
	}
	return line, nil
}

func (r *Repository) ValidatePlaylistKey(ctx context.Context, plainKey string) (Line, error) {
	keyHash := security.SHA256Hex(plainKey)

	var line Line
	var expiresAt sql.NullTime
	err := r.db.QueryRowContext(ctx, `
SELECT l.id, l.owner_reseller_id, l.username, l.status, l.expires_at, l.max_connections, l.created_at, l.updated_at
FROM playlist_keys pk
JOIN lines l ON l.id = pk.line_id
WHERE pk.key_hash = $1 AND pk.status = 'ACTIVE'
`, keyHash).Scan(
		&line.ID,
		&line.OwnerResellerID,
		&line.Username,
		&line.Status,
		&expiresAt,
		&line.MaxConnections,
		&line.CreatedAt,
		&line.UpdatedAt,
	)
	if err != nil {
		return Line{}, err
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		line.ExpiresAt = &t
	}
	if line.Status != "ACTIVE" {
		return Line{}, fmt.Errorf("line not active")
	}
	if line.ExpiresAt != nil && time.Now().After(*line.ExpiresAt) {
		return Line{}, fmt.Errorf("line expired")
	}

	_, _ = r.db.ExecContext(ctx, `
UPDATE playlist_keys
SET last_seen_at = NOW()
WHERE key_hash = $1
`, keyHash)

	return line, nil
}

func randomURLSafeToken(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
