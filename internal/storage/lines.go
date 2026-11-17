package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"kalyx/internal/security"

	"golang.org/x/crypto/bcrypt"
)

type Line struct {
	ID               int64                `json:"id"`
	OwnerResellerID  int64                `json:"owner_reseller_id"`
	OwnerUsername    string               `json:"owner_username,omitempty"`
	ClientUserID     *int64               `json:"client_user_id,omitempty"`
	Username         string               `json:"username"`
	Status           string               `json:"status"`
	ExpiresAt        *time.Time           `json:"expires_at,omitempty"`
	MaxConnections   int                  `json:"max_connections"`
	FirstIP          string               `json:"first_ip,omitempty"`
	LastIP           string               `json:"last_ip,omitempty"`
	FirstCountry     string               `json:"first_country,omitempty"`
	FirstCity        string               `json:"first_city,omitempty"`
	FirstISP         string               `json:"first_isp,omitempty"`
	ISPLockEnabled   bool                 `json:"isp_lock_enabled"`
	FirstUserAgent   string               `json:"first_user_agent,omitempty"`
	UALockEnabled    bool                 `json:"ua_lock_enabled"`
	UALockRebind     bool                 `json:"ua_lock_rebind_pending"`
	FirstASN         *int64               `json:"first_asn,omitempty"`
	ASNLockEnabled   bool                 `json:"asn_lock_enabled"`
	AllowedASN       []int64              `json:"allowed_asn,omitempty"`
	PlaylistLockMode string               `json:"playlist_lock_mode"`
	RestreamProfile  bool                 `json:"restream_profile"`
	StreamDNSEntryID *int64               `json:"stream_dns_entry_id,omitempty"`
	StreamDNSHost    string               `json:"stream_dns_host,omitempty"`
	LastLoginAt      *time.Time           `json:"last_login_at,omitempty"`
	LastChannel      string               `json:"last_channel,omitempty"`
	LastUserAgent    string               `json:"last_user_agent,omitempty"`
	LastServedBy     string               `json:"last_served_by,omitempty"`
	Notes            string               `json:"notes,omitempty"`
	ActiveSessions   int                  `json:"active_sessions,omitempty"`
	ActiveSlotCount  int                  `json:"active_slot_count,omitempty"`
	ActiveChannels   []string             `json:"active_channels,omitempty"`
	ActiveIPs        []string             `json:"active_ips,omitempty"`
	ActiveISPs       []string             `json:"active_isps,omitempty"`
	ConnectionSlots  []LineConnectionSlot `json:"connection_slots,omitempty"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
}

type LineConnectionSlot struct {
	SessionID      string `json:"session_id"`
	StreamID       string `json:"stream_id"`
	ClientIP       string `json:"client_ip"`
	UserAgent      string `json:"user_agent"`
	ServedByLB     string `json:"served_by_lb"`
	State          string `json:"state"`
	LastSeenUnixMs int64  `json:"last_seen_unix_ms"`
}

type CreateLineInput struct {
	OwnerResellerID  int64
	Username         string
	Password         string
	ExpiresAt        *time.Time
	MaxConnections   int
	Status           string
	PlaylistLockMode string
	RestreamProfile  bool
	StreamDNSEntryID *int64
}

type UpdateLineInput struct {
	OwnerResellerID   *int64
	Username          *string
	Status            *string
	ExpiresAt         *time.Time
	ExpiresAtSet      bool
	MaxConnections    *int
	AllowedASN        *[]int64
	Notes             *string
	ISPLockEnabled    *bool
	ASNLockEnabled    *bool
	UALockEnabled     *bool
	UALockRebind      *bool
	PlaylistLockMode  *string
	RestreamProfile   *bool
	StreamDNSEntryID  *int64
	StreamDNSEntrySet bool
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
    COUNT(*) FILTER (WHERE status IN ('ACTIVE', 'DEMO'))::int AS active_lines,
    COUNT(*) FILTER (WHERE status IN ('ACTIVE', 'DEMO'))::int AS slots_used,
    COALESCE(SUM(max_connections), 0)::int AS slots_total
FROM lines
`).Scan(&m.ActiveLines, &m.SlotsUsed, &m.SlotsTotal)
	if err != nil {
		return LineCapacityMetrics{}, err
	}
	return m, nil
}

func (r *Repository) ListLines(ctx context.Context, ownerResellerID *int64, limit int) ([]Line, error) {
	query := `
SELECT l.id, l.owner_reseller_id, u.username, l.client_user_id, l.username, l.status, l.expires_at, l.max_connections,
       l.first_ip::text, l.last_ip::text, l.first_country, l.first_city, l.first_isp, l.isp_lock_enabled, l.first_user_agent, l.ua_lock_enabled, l.ua_lock_rebind_pending, l.first_asn, l.asn_lock_enabled, l.allowed_asn, l.playlist_lock_mode, l.restream_profile, l.last_login_at, l.last_channel,
       l.last_user_agent, l.last_served_by, l.notes, l.stream_dns_entry_id, COALESCE(d.hostname, ''),
       l.created_at, l.updated_at
FROM lines l
LEFT JOIN users u ON u.id = l.owner_reseller_id
LEFT JOIN dns_entries d ON d.id = l.stream_dns_entry_id
`
	args := []any{}
	if ownerResellerID != nil {
		query += " WHERE l.owner_reseller_id = $1"
		args = append(args, *ownerResellerID)
	}
	if limit > 0 {
		if limit > 5000 {
			limit = 5000
		}
		query += fmt.Sprintf(" ORDER BY l.id DESC LIMIT %d", limit)
	} else {
		query += " ORDER BY l.id DESC"
	}

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Line
	for rows.Next() {
		var ln Line
		var expiresAt sql.NullTime
		var clientUserID sql.NullInt64
		var firstIP sql.NullString
		var lastIP sql.NullString
		var firstCountry sql.NullString
		var firstCity sql.NullString
		var firstISP sql.NullString
		var firstUserAgent sql.NullString
		var firstASN sql.NullInt64
		var ispLockEnabled bool
		var uaLockEnabled bool
		var uaLockRebind bool
		var asnLockEnabled bool
		var allowedASNRaw []byte
		var lastLoginAt sql.NullTime
		var lastChannel sql.NullString
		var lastUserAgent sql.NullString
		var lastServedBy sql.NullString
		var notes sql.NullString
		var streamDNSEntryID sql.NullInt64
		var streamDNSHost sql.NullString
		if err := rows.Scan(
			&ln.ID,
			&ln.OwnerResellerID,
			&ln.OwnerUsername,
			&clientUserID,
			&ln.Username,
			&ln.Status,
			&expiresAt,
			&ln.MaxConnections,
			&firstIP,
			&lastIP,
			&firstCountry,
			&firstCity,
			&firstISP,
			&ispLockEnabled,
			&firstUserAgent,
			&uaLockEnabled,
			&uaLockRebind,
			&firstASN,
			&asnLockEnabled,
			&allowedASNRaw,
			&ln.PlaylistLockMode,
			&ln.RestreamProfile,
			&lastLoginAt,
			&lastChannel,
			&lastUserAgent,
			&lastServedBy,
			&notes,
			&streamDNSEntryID,
			&streamDNSHost,
			&ln.CreatedAt,
			&ln.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if expiresAt.Valid {
			t := expiresAt.Time
			ln.ExpiresAt = &t
		}
		if clientUserID.Valid {
			v := clientUserID.Int64
			ln.ClientUserID = &v
		}
		if firstIP.Valid {
			ln.FirstIP = firstIP.String
		}
		if lastIP.Valid {
			ln.LastIP = lastIP.String
		}
		if firstCountry.Valid {
			ln.FirstCountry = firstCountry.String
		}
		if firstCity.Valid {
			ln.FirstCity = firstCity.String
		}
		if firstISP.Valid {
			ln.FirstISP = firstISP.String
		}
		ln.ISPLockEnabled = ispLockEnabled
		if firstUserAgent.Valid {
			ln.FirstUserAgent = firstUserAgent.String
		}
		ln.UALockEnabled = uaLockEnabled
		ln.UALockRebind = uaLockRebind
		ln.ASNLockEnabled = asnLockEnabled
		if firstASN.Valid {
			v := firstASN.Int64
			ln.FirstASN = &v
		}
		if len(allowedASNRaw) > 0 {
			_ = json.Unmarshal(allowedASNRaw, &ln.AllowedASN)
		}
		if lastLoginAt.Valid {
			t := lastLoginAt.Time
			ln.LastLoginAt = &t
		}
		if lastChannel.Valid {
			ln.LastChannel = lastChannel.String
		}
		if lastUserAgent.Valid {
			ln.LastUserAgent = lastUserAgent.String
		}
		if lastServedBy.Valid {
			ln.LastServedBy = lastServedBy.String
		}
		if notes.Valid {
			ln.Notes = notes.String
		}
		if streamDNSEntryID.Valid {
			v := streamDNSEntryID.Int64
			ln.StreamDNSEntryID = &v
		}
		if streamDNSHost.Valid {
			ln.StreamDNSHost = strings.TrimSpace(streamDNSHost.String)
		}
		out = append(out, ln)
	}
	return out, rows.Err()
}

func scanLineWithOwnerRow(scanner interface{ Scan(dest ...any) error }) (Line, error) {
	var ln Line
	var expiresAt sql.NullTime
	var clientUserID sql.NullInt64
	var firstIP sql.NullString
	var lastIP sql.NullString
	var firstCountry sql.NullString
	var firstCity sql.NullString
	var firstISP sql.NullString
	var firstUserAgent sql.NullString
	var firstASN sql.NullInt64
	var ispLockEnabled bool
	var uaLockEnabled bool
	var uaLockRebind bool
	var asnLockEnabled bool
	var allowedASNRaw []byte
	var lastLoginAt sql.NullTime
	var lastChannel sql.NullString
	var lastUserAgent sql.NullString
	var lastServedBy sql.NullString
	var notes sql.NullString
	var streamDNSEntryID sql.NullInt64
	var streamDNSHost sql.NullString
	if err := scanner.Scan(
		&ln.ID,
		&ln.OwnerResellerID,
		&ln.OwnerUsername,
		&clientUserID,
		&ln.Username,
		&ln.Status,
		&expiresAt,
		&ln.MaxConnections,
		&firstIP,
		&lastIP,
		&firstCountry,
		&firstCity,
		&firstISP,
		&ispLockEnabled,
		&firstUserAgent,
		&uaLockEnabled,
		&uaLockRebind,
		&firstASN,
		&asnLockEnabled,
		&allowedASNRaw,
		&ln.PlaylistLockMode,
		&ln.RestreamProfile,
		&lastLoginAt,
		&lastChannel,
		&lastUserAgent,
		&lastServedBy,
		&notes,
		&streamDNSEntryID,
		&streamDNSHost,
		&ln.CreatedAt,
		&ln.UpdatedAt,
	); err != nil {
		return Line{}, err
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		ln.ExpiresAt = &t
	}
	if clientUserID.Valid {
		v := clientUserID.Int64
		ln.ClientUserID = &v
	}
	if firstIP.Valid {
		ln.FirstIP = firstIP.String
	}
	if lastIP.Valid {
		ln.LastIP = lastIP.String
	}
	if firstCountry.Valid {
		ln.FirstCountry = firstCountry.String
	}
	if firstCity.Valid {
		ln.FirstCity = firstCity.String
	}
	if firstISP.Valid {
		ln.FirstISP = firstISP.String
	}
	ln.ISPLockEnabled = ispLockEnabled
	if firstUserAgent.Valid {
		ln.FirstUserAgent = firstUserAgent.String
	}
	ln.UALockEnabled = uaLockEnabled
	ln.UALockRebind = uaLockRebind
	ln.ASNLockEnabled = asnLockEnabled
	if firstASN.Valid {
		v := firstASN.Int64
		ln.FirstASN = &v
	}
	if len(allowedASNRaw) > 0 {
		_ = json.Unmarshal(allowedASNRaw, &ln.AllowedASN)
	}
	if lastLoginAt.Valid {
		t := lastLoginAt.Time
		ln.LastLoginAt = &t
	}
	if lastChannel.Valid {
		ln.LastChannel = lastChannel.String
	}
	if lastUserAgent.Valid {
		ln.LastUserAgent = lastUserAgent.String
	}
	if lastServedBy.Valid {
		ln.LastServedBy = lastServedBy.String
	}
	if notes.Valid {
		ln.Notes = notes.String
	}
	if streamDNSEntryID.Valid {
		v := streamDNSEntryID.Int64
		ln.StreamDNSEntryID = &v
	}
	if streamDNSHost.Valid {
		ln.StreamDNSHost = strings.TrimSpace(streamDNSHost.String)
	}
	return ln, nil
}

func (r *Repository) GetLineByID(ctx context.Context, lineID int64) (Line, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT l.id, l.owner_reseller_id, u.username, l.client_user_id, l.username, l.status, l.expires_at, l.max_connections,
       l.first_ip::text, l.last_ip::text, l.first_country, l.first_city, l.first_isp, l.isp_lock_enabled, l.first_user_agent, l.ua_lock_enabled, l.ua_lock_rebind_pending, l.first_asn, l.asn_lock_enabled, l.allowed_asn, l.playlist_lock_mode, l.restream_profile, l.last_login_at, l.last_channel,
       l.last_user_agent, l.last_served_by, l.notes, l.stream_dns_entry_id, COALESCE(d.hostname, ''),
       l.created_at, l.updated_at
FROM lines l
LEFT JOIN users u ON u.id = l.owner_reseller_id
LEFT JOIN dns_entries d ON d.id = l.stream_dns_entry_id
WHERE l.id = $1
`, lineID)
	return scanLineWithOwnerRow(row)
}

// GetLineMaxConnectionsByIDs returns authoritative playback limits for lines.
// Non-active/non-demo or expired lines are returned with limit 0.
func (r *Repository) GetLineMaxConnectionsByIDs(ctx context.Context, lineIDs []int64) (map[int64]int, error) {
	out := map[int64]int{}
	seen := map[int64]bool{}
	clean := make([]int64, 0, len(lineIDs))
	for _, id := range lineIDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, status, expires_at, max_connections
FROM lines
WHERE id = ANY($1::bigint[])
`, pqInt64Array(clean))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	for rows.Next() {
		var (
			id      int64
			status  string
			expires sql.NullTime
			maxConn int
		)
		if scanErr := rows.Scan(&id, &status, &expires, &maxConn); scanErr != nil {
			return nil, scanErr
		}
		normalizedStatus := strings.ToUpper(strings.TrimSpace(status))
		limit := maxConn
		if limit <= 0 {
			limit = 1
		}
		if normalizedStatus != "ACTIVE" && normalizedStatus != "DEMO" {
			limit = 0
		}
		if expires.Valid && now.After(expires.Time.UTC()) {
			limit = 0
		}
		out[id] = limit
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repository) GetLineByUsername(ctx context.Context, username string) (Line, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT l.id, l.owner_reseller_id, u.username, l.client_user_id, l.username, l.status, l.expires_at, l.max_connections,
       l.first_ip::text, l.last_ip::text, l.first_country, l.first_city, l.first_isp, l.isp_lock_enabled, l.first_user_agent, l.ua_lock_enabled, l.ua_lock_rebind_pending, l.first_asn, l.asn_lock_enabled, l.allowed_asn, l.playlist_lock_mode, l.restream_profile, l.last_login_at, l.last_channel,
       l.last_user_agent, l.last_served_by, l.notes, l.stream_dns_entry_id, COALESCE(d.hostname, ''),
       l.created_at, l.updated_at
FROM lines l
LEFT JOIN users u ON u.id = l.owner_reseller_id
LEFT JOIN dns_entries d ON d.id = l.stream_dns_entry_id
WHERE LOWER(TRIM(l.username)) = LOWER(TRIM($1))
`, strings.TrimSpace(username))
	return scanLineWithOwnerRow(row)
}

func (r *Repository) GetLineByPlaylistKey(ctx context.Context, plainKey string) (Line, error) {
	keyHash := security.SHA256Hex(strings.TrimSpace(plainKey))
	row := r.db.QueryRowContext(ctx, `
SELECT l.id, l.owner_reseller_id, u.username, l.client_user_id, l.username, l.status, l.expires_at, l.max_connections,
       l.first_ip::text, l.last_ip::text, l.first_country, l.first_city, l.first_isp, l.isp_lock_enabled, l.first_user_agent, l.ua_lock_enabled, l.ua_lock_rebind_pending, l.first_asn, l.asn_lock_enabled, l.allowed_asn, l.playlist_lock_mode, l.restream_profile, l.last_login_at, l.last_channel,
       l.last_user_agent, l.last_served_by, l.notes, l.stream_dns_entry_id, COALESCE(d.hostname, ''),
       l.created_at, l.updated_at
FROM playlist_keys pk
JOIN lines l ON l.id = pk.line_id
LEFT JOIN users u ON u.id = l.owner_reseller_id
LEFT JOIN dns_entries d ON d.id = l.stream_dns_entry_id
WHERE pk.key_hash = $1
`, keyHash)
	return scanLineWithOwnerRow(row)
}

func (r *Repository) GetLineStatusCounts(ctx context.Context) (LineStatusCounts, error) {
	var out LineStatusCounts
	err := r.db.QueryRowContext(ctx, `
SELECT
	COUNT(*)::int AS total,
	COUNT(*) FILTER (WHERE status IN ('ACTIVE', 'DEMO'))::int AS online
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
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if status != "ACTIVE" && status != "DEMO" {
		status = "ACTIVE"
	}
	lockMode := normalizePlaylistLockMode(in.PlaylistLockMode)
	if in.RestreamProfile {
		lockMode = "off"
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
	var streamDNSEntryID sql.NullInt64
	err = r.db.QueryRowContext(ctx, `
INSERT INTO lines (owner_reseller_id, username, password_hash, password_enc, enc_version, status, expires_at, max_connections, playlist_lock_mode, restream_profile, stream_dns_entry_id)
VALUES ($1, $2, $3, $4, 1, $5, $6, $7, $8, $9, $10)
RETURNING id, owner_reseller_id, username, status, expires_at, max_connections, playlist_lock_mode, restream_profile, stream_dns_entry_id, created_at, updated_at
`,
		in.OwnerResellerID, in.Username, string(pwHash), pwEnc, status, expiresAt, in.MaxConnections, lockMode, in.RestreamProfile, in.StreamDNSEntryID,
	).Scan(
		&line.ID,
		&line.OwnerResellerID,
		&line.Username,
		&line.Status,
		&createdExpires,
		&line.MaxConnections,
		&line.PlaylistLockMode,
		&line.RestreamProfile,
		&streamDNSEntryID,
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
	if streamDNSEntryID.Valid {
		v := streamDNSEntryID.Int64
		line.StreamDNSEntryID = &v
	}

	playlistKey, err := randomURLSafeToken(24)
	if err != nil {
		return Line{}, "", err
	}
	keyHash := security.SHA256Hex(playlistKey)
	keyEnc, err := security.EncryptString(playlistKey, encKey)
	if err != nil {
		return Line{}, "", err
	}

	if _, err := r.db.ExecContext(ctx, `
INSERT INTO playlist_keys (line_id, key_hash, key_enc, status)
VALUES ($1, $2, $3, 'ACTIVE')
`, line.ID, keyHash, keyEnc); err != nil {
		return Line{}, "", err
	}

	return line, playlistKey, nil
}

func (r *Repository) ImportLine(ctx context.Context, in CreateLineInput, encKey string, cost int) (Line, error) {
	if in.MaxConnections <= 0 {
		in.MaxConnections = 1
	}
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	switch status {
	case "ACTIVE", "DEMO", "SUSPENDED", "EXPIRED":
	default:
		status = "ACTIVE"
	}
	if cost < bcrypt.MinCost {
		cost = bcrypt.MinCost
	}
	lockMode := normalizePlaylistLockMode(in.PlaylistLockMode)
	if in.RestreamProfile {
		lockMode = "off"
	}
	pwHash, err := bcrypt.GenerateFromPassword([]byte(in.Password), cost)
	if err != nil {
		return Line{}, err
	}
	pwEnc, err := security.EncryptString(in.Password, encKey)
	if err != nil {
		return Line{}, err
	}
	var expiresAt any
	if in.ExpiresAt != nil {
		expiresAt = *in.ExpiresAt
	}
	var line Line
	var createdExpires sql.NullTime
	var streamDNSEntryID sql.NullInt64
	err = r.db.QueryRowContext(ctx, `
INSERT INTO lines (owner_reseller_id, username, password_hash, password_enc, enc_version, status, expires_at, max_connections, playlist_lock_mode, restream_profile, stream_dns_entry_id)
VALUES ($1, $2, $3, $4, 1, $5, $6, $7, $8, $9, $10)
RETURNING id, owner_reseller_id, username, status, expires_at, max_connections, playlist_lock_mode, restream_profile, stream_dns_entry_id, created_at, updated_at
`,
		in.OwnerResellerID, in.Username, string(pwHash), pwEnc, status, expiresAt, in.MaxConnections, lockMode, in.RestreamProfile, in.StreamDNSEntryID,
	).Scan(
		&line.ID,
		&line.OwnerResellerID,
		&line.Username,
		&line.Status,
		&createdExpires,
		&line.MaxConnections,
		&line.PlaylistLockMode,
		&line.RestreamProfile,
		&streamDNSEntryID,
		&line.CreatedAt,
		&line.UpdatedAt,
	)
	if err != nil {
		return Line{}, err
	}
	if createdExpires.Valid {
		t := createdExpires.Time
		line.ExpiresAt = &t
	}
	playlistKey, err := randomURLSafeToken(24)
	if err != nil {
		return Line{}, err
	}
	keyHash := security.SHA256Hex(playlistKey)
	keyEnc, err := security.EncryptString(playlistKey, encKey)
	if err != nil {
		return Line{}, err
	}
	if _, err := r.db.ExecContext(ctx, `
INSERT INTO playlist_keys (line_id, key_hash, key_enc, status)
VALUES ($1, $2, $3, 'ACTIVE')
`, line.ID, keyHash, keyEnc); err != nil {
		return Line{}, err
	}
	return line, nil
}

func (r *Repository) UpdateLine(ctx context.Context, lineID int64, in UpdateLineInput) error {
	if in.OwnerResellerID == nil && in.Username == nil && in.Status == nil && !in.ExpiresAtSet && in.MaxConnections == nil && in.AllowedASN == nil && in.Notes == nil && in.ISPLockEnabled == nil && in.ASNLockEnabled == nil && in.UALockEnabled == nil && in.UALockRebind == nil && in.PlaylistLockMode == nil && in.RestreamProfile == nil && !in.StreamDNSEntrySet {
		return nil
	}

	allowedASN := ""
	if in.AllowedASN != nil {
		raw, _ := json.Marshal(*in.AllowedASN)
		allowedASN = string(raw)
	}
	var notes sql.NullString
	if in.Notes != nil {
		notes = sql.NullString{String: strings.TrimSpace(*in.Notes), Valid: true}
	}
	var ispLockEnabled any = nil
	if in.ISPLockEnabled != nil {
		ispLockEnabled = *in.ISPLockEnabled
	}
	var asnLockEnabled any = nil
	if in.ASNLockEnabled != nil {
		asnLockEnabled = *in.ASNLockEnabled
	}
	var uaLockEnabled any = nil
	if in.UALockEnabled != nil {
		uaLockEnabled = *in.UALockEnabled
	}
	var uaLockRebind any = nil
	if in.UALockRebind != nil {
		uaLockRebind = *in.UALockRebind
	}
	var playlistLockMode any = nil
	if in.PlaylistLockMode != nil {
		playlistLockMode = normalizePlaylistLockMode(*in.PlaylistLockMode)
	}
	var restreamProfile any = nil
	if in.RestreamProfile != nil {
		restreamProfile = *in.RestreamProfile
	}
	var username any = nil
	if in.Username != nil {
		u := strings.TrimSpace(*in.Username)
		if u != "" {
			username = u
		}
	}
	var streamDNSEntryID any = nil
	if in.StreamDNSEntrySet {
		streamDNSEntryID = in.StreamDNSEntryID
	}

	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET
    owner_reseller_id = COALESCE($17, owner_reseller_id),
    username = COALESCE($2, username),
    status = CASE
        WHEN UPPER(COALESCE($3, status)) = 'DEMO'
         AND (
            (CASE WHEN $16::boolean THEN $4 ELSE expires_at END) IS NULL
            OR (CASE WHEN $16::boolean THEN $4 ELSE expires_at END) > NOW() + INTERVAL '24 hours'
         )
        THEN 'ACTIVE'
        ELSE COALESCE($3, status)
    END,
    expires_at = CASE
        WHEN $16::boolean THEN $4
        ELSE expires_at
    END,
    max_connections = COALESCE($5, max_connections),
    allowed_asn = CASE WHEN $6 = '' THEN allowed_asn ELSE $6::jsonb END,
    notes = COALESCE($7, notes),
    isp_lock_enabled = CASE
        WHEN COALESCE($13, restream_profile) THEN FALSE
        ELSE COALESCE($8, isp_lock_enabled)
    END,
    playlist_lock_mode = CASE
        WHEN COALESCE($13, restream_profile) THEN 'off'
        ELSE COALESCE($9, playlist_lock_mode)
    END,
    asn_lock_enabled = CASE
        WHEN COALESCE($13, restream_profile) THEN FALSE
        ELSE COALESCE($10, asn_lock_enabled)
    END,
    ua_lock_enabled = CASE
        WHEN COALESCE($13, restream_profile) THEN FALSE
        ELSE COALESCE($11, ua_lock_enabled)
    END,
    ua_lock_rebind_pending = CASE
        WHEN COALESCE($13, restream_profile) THEN FALSE
        WHEN COALESCE($11, ua_lock_enabled) = FALSE THEN FALSE
        ELSE COALESCE($12, ua_lock_rebind_pending)
    END,
    restream_profile = COALESCE($13, restream_profile),
    stream_dns_entry_id = CASE
        WHEN $14::boolean THEN $15
        ELSE stream_dns_entry_id
    END,
    updated_at = NOW()
WHERE id = $1
`, lineID, username, in.Status, in.ExpiresAt, in.MaxConnections, allowedASN, notes, ispLockEnabled, playlistLockMode, asnLockEnabled, uaLockEnabled, uaLockRebind, restreamProfile, in.StreamDNSEntrySet, streamDNSEntryID, in.ExpiresAtSet, in.OwnerResellerID)
	return err
}

func (r *Repository) AddLineAllowedASN(ctx context.Context, lineID int64, asn int64) error {
	if lineID <= 0 || asn <= 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET allowed_asn = CASE
    WHEN allowed_asn @> to_jsonb(ARRAY[$2]::bigint[]) THEN allowed_asn
    ELSE allowed_asn || to_jsonb(ARRAY[$2]::bigint[])
END,
updated_at = NOW()
WHERE id = $1
`, lineID, asn)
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

func (r *Repository) GetLineUsername(ctx context.Context, lineID int64) (string, error) {
	var username string
	err := r.db.QueryRowContext(ctx, `SELECT username FROM lines WHERE id = $1`, lineID).Scan(&username)
	return username, err
}

func (r *Repository) ExtendLine(ctx context.Context, lineID int64, months int, test24h bool, connectionIncrement int, promoteToActive bool, durationHours int) error {
	if connectionIncrement < 0 {
		connectionIncrement = 0
	}
	if durationHours > 0 {
		_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET expires_at = COALESCE(GREATEST(expires_at, NOW()), NOW()) + make_interval(hours => $2),
    max_connections = GREATEST(1, COALESCE(max_connections, 1) + $3),
    status = CASE WHEN $4 THEN 'ACTIVE' ELSE status END,
    updated_at = NOW()
WHERE id = $1
`, lineID, durationHours, connectionIncrement, promoteToActive)
		return err
	}
	if test24h {
		_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET expires_at = COALESCE(GREATEST(expires_at, NOW()), NOW()) + INTERVAL '24 hours',
    max_connections = GREATEST(1, COALESCE(max_connections, 1) + $2),
    status = CASE WHEN $3 THEN 'ACTIVE' ELSE status END,
    updated_at = NOW()
WHERE id = $1
`, lineID, connectionIncrement, promoteToActive)
		return err
	}

	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET expires_at = COALESCE(GREATEST(expires_at, NOW()), NOW()) + make_interval(months => $2),
    max_connections = GREATEST(1, COALESCE(max_connections, 1) + $3),
    status = CASE WHEN $4 THEN 'ACTIVE' ELSE status END,
    updated_at = NOW()
WHERE id = $1
`, lineID, months, connectionIncrement, promoteToActive)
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

func (r *Repository) ResolveLineStreamDNSHost(ctx context.Context, lineID int64) (string, *int64, error) {
	if lineID <= 0 {
		return "", nil, fmt.Errorf("invalid line id")
	}
	var host sql.NullString
	var dnsID sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT d.hostname, d.id
FROM lines l
JOIN dns_entries d ON d.id = l.stream_dns_entry_id
WHERE l.id = $1
  AND COALESCE(d.state, '') = 'ACTIVE'
LIMIT 1
`, lineID).Scan(&host, &dnsID)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil, nil
		}
		return "", nil, err
	}
	if !host.Valid || strings.TrimSpace(host.String) == "" {
		return "", nil, nil
	}
	var outID *int64
	if dnsID.Valid {
		v := dnsID.Int64
		outID = &v
	}
	return strings.TrimSpace(host.String), outID, nil
}

func (r *Repository) SetLinePassword(ctx context.Context, lineID int64, password string, encKey string) error {
	if lineID <= 0 {
		return fmt.Errorf("invalid line id")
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
UPDATE lines
SET password_hash = $2,
    password_enc = $3,
    enc_version = 1,
    updated_at = NOW()
WHERE id = $1
`, lineID, string(hash), passwordEnc)
	return err
}

func (r *Repository) InsertAudit(ctx context.Context, actorUserID int64, action, targetType string, targetID int64, ip, userAgent string) error {
	metadata := fmt.Sprintf(`{"target_id":"%d"}`, targetID)
	_, err := r.db.ExecContext(ctx, `
INSERT INTO audit_logs (actor_user_id, action, target_type, target_id, ip, user_agent, metadata)
VALUES ($1, $2, $3, $4, NULLIF($5, '')::inet, $6, $7::jsonb)
`, actorUserID, action, targetType, fmt.Sprintf("%d", targetID), ip, userAgent, metadata)
	return err
}

func (r *Repository) ValidateLineCredentials(ctx context.Context, username, password, loginIP, loginCountry, loginCity, loginISP, lastChannel, userAgent string, loginASN int64) (Line, error) {
	var line Line
	var pwHash string
	var expiresAt sql.NullTime
	var firstIP sql.NullString
	var lastIP sql.NullString
	var firstCountry sql.NullString
	var firstASN sql.NullInt64
	var allowedASNRaw []byte
	var lastLoginAt sql.NullTime
	var lastSeenChannel sql.NullString
	err := r.db.QueryRowContext(ctx, `
SELECT id, owner_reseller_id, username, password_hash, status, expires_at, max_connections,
       first_ip::text, last_ip::text, first_country, first_city, first_isp, isp_lock_enabled, first_user_agent, ua_lock_enabled, ua_lock_rebind_pending, first_asn, asn_lock_enabled, allowed_asn, playlist_lock_mode, restream_profile, last_login_at, last_channel,
       created_at, updated_at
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
		&firstIP,
		&lastIP,
		&firstCountry,
		&line.FirstCity,
		&line.FirstISP,
		&line.ISPLockEnabled,
		&line.FirstUserAgent,
		&line.UALockEnabled,
		&line.UALockRebind,
		&firstASN,
		&line.ASNLockEnabled,
		&allowedASNRaw,
		&line.PlaylistLockMode,
		&line.RestreamProfile,
		&lastLoginAt,
		&lastSeenChannel,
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
	if firstIP.Valid {
		line.FirstIP = firstIP.String
	}
	if lastIP.Valid {
		line.LastIP = lastIP.String
	}
	if firstCountry.Valid {
		line.FirstCountry = firstCountry.String
	}
	if firstASN.Valid {
		v := firstASN.Int64
		line.FirstASN = &v
	}
	if len(allowedASNRaw) > 0 {
		_ = json.Unmarshal(allowedASNRaw, &line.AllowedASN)
	}
	if lastLoginAt.Valid {
		t := lastLoginAt.Time
		line.LastLoginAt = &t
	}
	if lastSeenChannel.Valid {
		line.LastChannel = lastSeenChannel.String
	}

	if err := bcrypt.CompareHashAndPassword([]byte(pwHash), []byte(password)); err != nil {
		return Line{}, fmt.Errorf("invalid credentials")
	}
	if line.Status != "ACTIVE" && line.Status != "DEMO" {
		return Line{}, fmt.Errorf("line not active")
	}
	if line.ExpiresAt != nil && time.Now().After(*line.ExpiresAt) {
		return Line{}, fmt.Errorf("line expired")
	}
	if err := r.ApplyLineLoginMetadata(ctx, line.ID, loginIP, loginCountry, loginCity, loginISP, loginASN, lastChannel, userAgent); err != nil {
		return Line{}, err
	}
	return line, nil
}

func (r *Repository) ValidatePlaylistKey(ctx context.Context, plainKey, loginIP, loginCountry, loginCity, loginISP, lastChannel, userAgent string, loginASN int64) (Line, error) {
	keyHash := security.SHA256Hex(plainKey)

	var line Line
	var expiresAt sql.NullTime
	var firstIP sql.NullString
	var lastIP sql.NullString
	var firstCountry sql.NullString
	var firstASN sql.NullInt64
	var allowedASNRaw []byte
	var lastLoginAt sql.NullTime
	var lastSeenChannel sql.NullString
	err := r.db.QueryRowContext(ctx, `
SELECT l.id, l.owner_reseller_id, l.username, l.status, l.expires_at, l.max_connections,
       l.first_ip::text, l.last_ip::text, l.first_country, l.first_city, l.first_isp, l.isp_lock_enabled, l.first_user_agent, l.ua_lock_enabled, l.ua_lock_rebind_pending, l.first_asn, l.asn_lock_enabled, l.allowed_asn, l.playlist_lock_mode, l.restream_profile, l.last_login_at, l.last_channel,
       l.created_at, l.updated_at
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
		&firstIP,
		&lastIP,
		&firstCountry,
		&line.FirstCity,
		&line.FirstISP,
		&line.ISPLockEnabled,
		&line.FirstUserAgent,
		&line.UALockEnabled,
		&line.UALockRebind,
		&firstASN,
		&line.ASNLockEnabled,
		&allowedASNRaw,
		&line.PlaylistLockMode,
		&line.RestreamProfile,
		&lastLoginAt,
		&lastSeenChannel,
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
	if firstIP.Valid {
		line.FirstIP = firstIP.String
	}
	if lastIP.Valid {
		line.LastIP = lastIP.String
	}
	if firstCountry.Valid {
		line.FirstCountry = firstCountry.String
	}
	if firstASN.Valid {
		v := firstASN.Int64
		line.FirstASN = &v
	}
	if len(allowedASNRaw) > 0 {
		_ = json.Unmarshal(allowedASNRaw, &line.AllowedASN)
	}
	if lastLoginAt.Valid {
		t := lastLoginAt.Time
		line.LastLoginAt = &t
	}
	if lastSeenChannel.Valid {
		line.LastChannel = lastSeenChannel.String
	}
	if line.Status != "ACTIVE" && line.Status != "DEMO" {
		return Line{}, fmt.Errorf("line not active")
	}
	if line.ExpiresAt != nil && time.Now().After(*line.ExpiresAt) {
		return Line{}, fmt.Errorf("line expired")
	}
	if !line.RestreamProfile {
		lockMode := normalizePlaylistLockMode(line.PlaylistLockMode)
		if lockMode == "strict" {
			boundIP := strings.TrimSpace(line.FirstIP)
			currentIP := strings.TrimSpace(loginIP)
			if boundIP != "" && currentIP != "" && boundIP != currentIP {
				return Line{}, fmt.Errorf("playlist ip locked")
			}
		}
		if lockMode == "soft" {
			boundCountry := strings.TrimSpace(strings.ToUpper(line.FirstCountry))
			currentCountry := strings.TrimSpace(strings.ToUpper(loginCountry))
			if boundCountry != "" && currentCountry != "" && boundCountry != currentCountry {
				return Line{}, fmt.Errorf("playlist country soft-lock mismatch")
			}
		}
		if lockMode == "isp" {
			boundISP := strings.TrimSpace(line.FirstISP)
			currentISP := strings.TrimSpace(loginISP)
			if boundISP != "" && currentISP != "" && !strings.EqualFold(boundISP, currentISP) {
				return Line{}, fmt.Errorf("playlist isp lock mismatch")
			}
		}
		if line.UALockEnabled && !line.UALockRebind {
			boundUA := strings.TrimSpace(line.FirstUserAgent)
			currentUA := strings.TrimSpace(userAgent)
			if boundUA != "" && currentUA != "" && !strings.EqualFold(boundUA, currentUA) {
				return Line{}, fmt.Errorf("playlist user-agent lock mismatch")
			}
		}
	}

	_, _ = r.db.ExecContext(ctx, `
UPDATE playlist_keys
SET last_seen_at = NOW()
WHERE key_hash = $1
`, keyHash)
	if err := r.ApplyLineLoginMetadata(ctx, line.ID, loginIP, loginCountry, loginCity, loginISP, loginASN, lastChannel, userAgent); err != nil {
		return Line{}, err
	}

	return line, nil
}

func (r *Repository) ApplyLineLoginMetadata(ctx context.Context, lineID int64, loginIP, loginCountry, loginCity, loginISP string, loginASN int64, lastChannel, userAgent string) error {
	if lineID <= 0 {
		return nil
	}
	loginIP = strings.TrimSpace(loginIP)
	loginCountry = strings.TrimSpace(strings.ToUpper(loginCountry))
	loginCity = strings.TrimSpace(loginCity)
	loginISP = strings.TrimSpace(loginISP)
	lastChannel = strings.TrimSpace(lastChannel)
	userAgent = strings.TrimSpace(userAgent)
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var (
		firstASN        sql.NullInt64
		firstISP        sql.NullString
		firstUA         sql.NullString
		ispLock         bool
		asnLock         bool
		uaLock          bool
		uaRebindPending bool
		restreamProfile bool
	)
	if err := tx.QueryRowContext(ctx, `
SELECT first_asn, first_isp, first_user_agent, isp_lock_enabled, asn_lock_enabled, ua_lock_enabled, ua_lock_rebind_pending, restream_profile
FROM lines
WHERE id = $1
FOR UPDATE
`, lineID).Scan(&firstASN, &firstISP, &firstUA, &ispLock, &asnLock, &uaLock, &uaRebindPending, &restreamProfile); err != nil {
		return err
	}
	if restreamProfile {
		ispLock = false
		asnLock = false
		uaLock = false
		uaRebindPending = false
	}
	if asnLock && firstASN.Valid && loginASN > 0 && firstASN.Int64 != loginASN {
		_ = r.InsertAuditEvent(ctx, nil, "LINE_ASN_BLOCK", "line", fmt.Sprintf("%d", lineID), loginIP, "", map[string]any{
			"line_id":   lineID,
			"first_asn": firstASN.Int64,
			"login_asn": loginASN,
		})
		return fmt.Errorf("asn locked")
	}
	if ispLock {
		first := strings.TrimSpace(firstISP.String)
		if first != "" && loginISP != "" && !strings.EqualFold(first, loginISP) {
			_ = r.InsertAuditEvent(ctx, nil, "LINE_ISP_BLOCK", "line", fmt.Sprintf("%d", lineID), loginIP, "", map[string]any{
				"line_id":   lineID,
				"first_isp": first,
				"login_isp": loginISP,
				"country":   loginCountry,
				"city":      loginCity,
			})
			return fmt.Errorf("isp locked")
		}
	}
	if uaLock && !uaRebindPending {
		first := strings.TrimSpace(firstUA.String)
		if first != "" && userAgent != "" && !strings.EqualFold(first, userAgent) {
			_ = r.InsertAuditEvent(ctx, nil, "LINE_UA_BLOCK", "line", fmt.Sprintf("%d", lineID), loginIP, userAgent, map[string]any{
				"line_id":          lineID,
				"first_user_agent": first,
				"login_user_agent": userAgent,
			})
			return fmt.Errorf("user-agent locked")
		}
	}
	isFirstASNBind := !firstASN.Valid && loginASN > 0
	isFirstISPBind := strings.TrimSpace(firstISP.String) == "" && loginISP != ""
	isFirstUABind := uaLock && userAgent != "" && (strings.TrimSpace(firstUA.String) == "" || uaRebindPending)

	_, err = tx.ExecContext(ctx, `
UPDATE lines
SET
    first_ip = COALESCE(first_ip, NULLIF($2, '')::inet),
    last_ip = CASE WHEN NULLIF($2, '') IS NULL THEN last_ip ELSE NULLIF($2, '')::inet END,
    first_country = CASE WHEN NULLIF($3, '') IS NULL THEN first_country ELSE $3 END,
    first_city = CASE WHEN NULLIF($4, '') IS NULL THEN first_city ELSE $4 END,
    first_isp = CASE WHEN NULLIF($5, '') IS NULL THEN first_isp ELSE $5 END,
    first_asn = CASE WHEN first_asn IS NULL AND $6 > 0 THEN $6 ELSE first_asn END,
    last_login_at = NOW(),
    last_channel = CASE WHEN NULLIF($7, '') IS NULL THEN last_channel ELSE $7 END,
    last_user_agent = CASE WHEN NULLIF($8, '') IS NULL THEN last_user_agent ELSE $8 END,
    first_user_agent = CASE
        WHEN ua_lock_enabled AND NULLIF($8, '') IS NOT NULL AND (NULLIF(TRIM(first_user_agent), '') IS NULL OR ua_lock_rebind_pending) THEN $8
        ELSE first_user_agent
    END,
    ua_lock_rebind_pending = CASE
        WHEN ua_lock_enabled AND ua_lock_rebind_pending AND NULLIF($8, '') IS NOT NULL THEN FALSE
        ELSE ua_lock_rebind_pending
    END,
    updated_at = NOW()
WHERE id = $1
`, lineID, loginIP, loginCountry, loginCity, loginISP, loginASN, lastChannel, userAgent)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if isFirstASNBind {
		_ = r.InsertAuditEvent(ctx, nil, "LINE_FIRST_ASN_BIND", "line", fmt.Sprintf("%d", lineID), loginIP, "", map[string]any{
			"line_id": lineID,
			"asn":     loginASN,
			"country": loginCountry,
		})
	}
	if isFirstISPBind {
		_ = r.InsertAuditEvent(ctx, nil, "LINE_FIRST_ISP_BIND", "line", fmt.Sprintf("%d", lineID), loginIP, "", map[string]any{
			"line_id": lineID,
			"isp":     loginISP,
			"city":    loginCity,
			"country": loginCountry,
		})
	}
	if isFirstUABind {
		_ = r.InsertAuditEvent(ctx, nil, "LINE_FIRST_UA_BIND", "line", fmt.Sprintf("%d", lineID), loginIP, userAgent, map[string]any{
			"line_id":    lineID,
			"user_agent": userAgent,
		})
	}
	return nil
}

func (r *Repository) SetLineServedBy(ctx context.Context, lineID int64, servedBy string) error {
	servedBy = strings.TrimSpace(servedBy)
	if lineID <= 0 {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET last_served_by = CASE WHEN NULLIF($2, '') IS NULL THEN last_served_by ELSE $2 END,
    updated_at = NOW()
WHERE id = $1
`, lineID, servedBy)
	return err
}

func (r *Repository) MarkLinePlaybackActivity(ctx context.Context, lineID int64, streamID string, clientIP string, userAgent string, servedBy string) error {
	if lineID <= 0 {
		return nil
	}
	streamID = strings.TrimSpace(streamID)
	clientIP = strings.TrimSpace(clientIP)
	userAgent = strings.TrimSpace(userAgent)
	servedBy = strings.TrimSpace(servedBy)
	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET
    last_login_at = NOW(),
    last_channel = CASE WHEN NULLIF($2, '') IS NULL THEN last_channel ELSE $2 END,
    last_ip = CASE WHEN NULLIF($3, '') IS NULL THEN last_ip ELSE NULLIF($3, '')::inet END,
    last_user_agent = CASE WHEN NULLIF($4, '') IS NULL THEN last_user_agent ELSE $4 END,
    last_served_by = CASE WHEN NULLIF($5, '') IS NULL THEN last_served_by ELSE $5 END,
    updated_at = NOW()
WHERE id = $1
`, lineID, streamID, clientIP, userAgent, servedBy)
	return err
}

func (r *Repository) LinkLineClientUser(ctx context.Context, lineID, clientUserID int64) error {
	if lineID <= 0 || clientUserID <= 0 {
		return fmt.Errorf("invalid line/client user id")
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE lines
SET client_user_id = $2, updated_at = NOW()
WHERE id = $1
`, lineID, clientUserID)
	return err
}

type PlayableStream struct {
	ID        int64     `json:"id"`
	BouquetID int64     `json:"bouquet_id"`
	Name      string    `json:"name"`
	LogoURL   string    `json:"logo_url"`
	EPGID     string    `json:"epg_id"`
	Type      string    `json:"stream_type"`
	ListOrder int       `json:"list_order"`
	CreatedAt time.Time `json:"created_at"`
}

func (r *Repository) ListLinePlayableStreams(ctx context.Context, lineID int64) ([]PlayableStream, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT s.id, s.bouquet_id, s.name, s.logo_url, s.epg_id, s.stream_type, COALESCE(s.list_order, 0), s.created_at
FROM line_bouquets lb
JOIN bouquets b ON b.id = lb.bouquet_id
JOIN streams s ON s.bouquet_id = b.id
LEFT JOIN bouquet_items bi
  ON bi.bouquet_id = b.id
 AND bi.content_id = s.id
 AND bi.content_type IN ('live', 'radio')
LEFT JOIN (
  SELECT bouquet_id, COUNT(*)::bigint AS mapped_count
  FROM bouquet_items
  WHERE content_type IN ('live', 'radio')
  GROUP BY bouquet_id
) bm ON bm.bouquet_id = b.id
WHERE lb.line_id = $1
  AND b.status = 'active'
  AND s.status = 'active'
  AND (COALESCE(bm.mapped_count, 0) = 0 OR bi.id IS NOT NULL)
ORDER BY
  COALESCE(b.list_order, 0) ASC,
  b.id ASC,
  CASE WHEN bi.id IS NULL THEN 1 ELSE 0 END ASC,
  bi.id ASC,
  COALESCE(s.list_order, 0) ASC,
  s.id ASC
`, lineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlayableStream{}
	for rows.Next() {
		var item PlayableStream
		if err := rows.Scan(&item.ID, &item.BouquetID, &item.Name, &item.LogoURL, &item.EPGID, &item.Type, &item.ListOrder, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetLinePlaylistKeyPlain(ctx context.Context, lineID int64, encKey string) (string, error) {
	var payload sql.NullString
	if err := r.db.QueryRowContext(ctx, `
SELECT key_enc
FROM playlist_keys
WHERE line_id = $1 AND status = 'ACTIVE'
`, lineID).Scan(&payload); err != nil {
		return "", err
	}
	if !payload.Valid || strings.TrimSpace(payload.String) == "" {
		return "", fmt.Errorf("playlist key unavailable; regenerate required")
	}
	return security.DecryptString(payload.String, encKey)
}

func (r *Repository) RegenerateLinePlaylistKey(ctx context.Context, lineID int64, encKey string) (string, error) {
	if lineID <= 0 {
		return "", fmt.Errorf("invalid line id")
	}
	playlistKey, err := randomURLSafeToken(24)
	if err != nil {
		return "", err
	}
	keyHash := security.SHA256Hex(playlistKey)
	keyEnc, err := security.EncryptString(playlistKey, encKey)
	if err != nil {
		return "", err
	}
	_, err = r.db.ExecContext(ctx, `
INSERT INTO playlist_keys (line_id, key_hash, key_enc, status, created_at, revoked_at, last_seen_at, last_seen_ip)
VALUES ($1, $2, $3, 'ACTIVE', NOW(), NULL, NULL, NULL)
ON CONFLICT (line_id) DO UPDATE
SET key_hash = EXCLUDED.key_hash,
    key_enc = EXCLUDED.key_enc,
    status = 'ACTIVE',
    revoked_at = NULL,
    last_seen_at = NULL,
    last_seen_ip = NULL
`, lineID, keyHash, keyEnc)
	if err != nil {
		return "", err
	}
	return playlistKey, nil
}

func normalizePlaylistLockMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "off", "soft", "strict", "isp":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "off"
	}
}

func randomURLSafeToken(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
