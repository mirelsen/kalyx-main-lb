package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var cesboPlayIndexM3U8Path = regexp.MustCompile(`(?i)^/play/[^/]+/index\.m3u8/?$`)

type Stream struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	StreamType string    `json:"stream_type"`
	BouquetID  int64     `json:"bouquet_id"`
	Bouquet    string    `json:"bouquet_name,omitempty"`
	ListOrder  int       `json:"list_order"`
	Status     string    `json:"status"`
	LogoURL    string    `json:"logo_url"`
	EPGID      string    `json:"epg_id"`
	Notes      string    `json:"notes"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type StreamSource struct {
	ID             int64      `json:"id"`
	StreamID       int64      `json:"stream_id"`
	SourceURL      string     `json:"source_url"`
	Priority       int        `json:"priority"`
	IsActive       bool       `json:"is_active"`
	SourceType     string     `json:"source_type"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ProbeStatus    string     `json:"probe_status,omitempty"`
	ProbeWidth     int        `json:"probe_width,omitempty"`
	ProbeHeight    int        `json:"probe_height,omitempty"`
	ProbeError     string     `json:"probe_error,omitempty"`
	ProbeCheckedAt *time.Time `json:"probe_checked_at,omitempty"`
}

type StreamSourceProbeInput struct {
	SourceID  int64
	StreamID  int64
	Status    string
	Width     int
	Height    int
	Error     string
	CheckedAt time.Time
}

type StreamSettings struct {
	ID                      int64             `json:"id"`
	StreamID                int64             `json:"stream_id"`
	DeliveryMode            string            `json:"delivery_mode"`
	FFmpegProfileID         string            `json:"ffmpeg_profile_id,omitempty"`
	OnDemand                bool              `json:"on_demand"`
	OnDemandIdleTimeoutSec  int               `json:"on_demand_idle_timeout_sec"`
	UseCache                bool              `json:"use_cache"`
	RestartOnFail           bool              `json:"restart_on_fail"`
	ScheduledRestartEnabled bool              `json:"scheduled_restart_enabled"`
	ScheduledRestartTime    string            `json:"scheduled_restart_time,omitempty"`
	ScheduledRestartDays    []string          `json:"scheduled_restart_days,omitempty"`
	ProbeTimeoutSec         int               `json:"probe_timeout_sec"`
	ReadTimeoutSec          int               `json:"read_timeout_sec"`
	UserAgent               string            `json:"user_agent,omitempty"`
	HTTPReferrer            string            `json:"http_referrer,omitempty"`
	CustomHeaders           map[string]string `json:"custom_headers_json,omitempty"`
	ArchiveEnabled          bool              `json:"archive_enabled"`
	ArchiveHours            int               `json:"archive_hours"`
	ArchiveNodeID           *int64            `json:"archive_node_id,omitempty"`
	CreatedAt               time.Time         `json:"created_at"`
	UpdatedAt               time.Time         `json:"updated_at"`
}

type DesiredStreamBuildData struct {
	ID                     int64
	StreamType             string
	Notes                  string
	BouquetType            string
	UserAgent              string
	HTTPReferrer           string
	FFmpegProfileID        string
	OnDemandIdleTimeoutSec int
	CustomHeaders          map[string]string
	OverrideURL            string
	Sources                []StreamSource
}

type StreamNode struct {
	ID        int64     `json:"id"`
	StreamID  int64     `json:"stream_id"`
	NodeID    int64     `json:"node_id"`
	NodeName  string    `json:"node_name,omitempty"`
	Role      string    `json:"role"`
	IsEnabled bool      `json:"is_enabled"`
	CreatedAt time.Time `json:"created_at"`
}

type StreamRuntime struct {
	ID              int64      `json:"id"`
	StreamID        int64      `json:"stream_id"`
	NodeID          int64      `json:"node_id"`
	NodeName        string     `json:"node_name,omitempty"`
	CurrentSourceID *int64     `json:"current_source_id,omitempty"`
	CurrentSource   string     `json:"current_source,omitempty"`
	IsRunning       bool       `json:"is_running"`
	RuntimeStatus   string     `json:"runtime_status,omitempty"`
	LastOKAt        *time.Time `json:"last_ok_at,omitempty"`
	LastOutputAt    *time.Time `json:"last_output_at,omitempty"`
	RestartCount    int        `json:"restart_count"`
	SourceFailCount int        `json:"source_fail_count"`
	LastSwitchAt    *time.Time `json:"last_switch_at,omitempty"`
	LastStartAt     *time.Time `json:"last_start_at,omitempty"`
	LastStopAt      *time.Time `json:"last_stop_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastSeenAt      *time.Time `json:"last_seen_at,omitempty"`
	ViewerCount     int        `json:"viewer_count"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type StreamNodeSourceOverride struct {
	ID         int64     `json:"id"`
	StreamID   int64     `json:"stream_id"`
	NodeID     int64     `json:"node_id"`
	SourceURL  string    `json:"source_url"`
	SourceType string    `json:"source_type"`
	IsActive   bool      `json:"is_active"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type StreamRuntimeInput struct {
	NodeID          int64
	CurrentSourceID *int64
	IsRunning       bool
	RuntimeStatus   string
	LastOKAt        *time.Time
	LastOutputAt    *time.Time
	RestartCount    int
	SourceFailCount int
	LastSwitchAt    *time.Time
	LastError       string
	LastSeenAt      *time.Time
}

type StreamListItem struct {
	Stream
	DeliveryMode           string     `json:"delivery_mode"`
	FFmpegProfileID        string     `json:"ffmpeg_profile_id,omitempty"`
	OnDemand               bool       `json:"on_demand"`
	OnDemandIdleTimeoutSec int        `json:"on_demand_idle_timeout_sec"`
	SourceCount            int        `json:"source_count"`
	SourceHosts            string     `json:"source_hosts,omitempty"`
	Running                bool       `json:"running"`
	RuntimeStatus          string     `json:"runtime_status,omitempty"`
	RuntimeViewers         int        `json:"runtime_viewer_count"`
	RuntimeLastSeen        *time.Time `json:"runtime_last_seen_at,omitempty"`
	RuntimeLastStart       *time.Time `json:"runtime_last_start_at,omitempty"`
	RuntimeError           string     `json:"runtime_last_error,omitempty"`
	ArchiveEnabled         bool       `json:"archive_enabled"`
	ArchiveHours           int        `json:"archive_hours"`
	ArchiveNodeID          *int64     `json:"archive_node_id,omitempty"`
}

func (r *Repository) ListStreams(ctx context.Context, includeDisabled bool) ([]StreamListItem, error) {
	query := `
SELECT s.id, s.name, s.stream_type, s.bouquet_id, COALESCE(b.name, ''), COALESCE(s.list_order, 0), s.status, s.logo_url, s.epg_id, s.notes, s.created_at, s.updated_at,
       COALESCE(st.delivery_mode, 'direct') AS delivery_mode,
       COALESCE(st.ffmpeg_profile_id, '') AS ffmpeg_profile_id,
       COALESCE(st.on_demand, FALSE) AS on_demand,
       COALESCE(st.on_demand_idle_timeout_sec, 0) AS on_demand_idle_timeout_sec,
       COALESCE(st.archive_enabled, FALSE) AS archive_enabled,
       COALESCE(st.archive_hours, 0) AS archive_hours,
       st.archive_node_id,
       (SELECT COUNT(*)::int FROM stream_sources ss WHERE ss.stream_id = s.id) AS source_count,
       COALESCE(rt.running, FALSE),
       COALESCE(rt.runtime_status, 'offline') AS runtime_status,
       COALESCE(rt.viewers, 0),
       rt.last_seen_at,
       rt.last_start_at,
       COALESCE(rt.last_error, '')
FROM streams s
JOIN bouquets b ON b.id = s.bouquet_id
LEFT JOIN stream_settings st ON st.stream_id = s.id
LEFT JOIN LATERAL (
    SELECT
        bool_or(sr.is_running OR LOWER(COALESCE(sr.runtime_status, '')) IN ('running', 'restarting', 'switching_source')) AS running,
        CASE
            WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'running') THEN 'running'
            WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'restarting') THEN 'restarting'
            WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'switching_source') THEN 'switching_source'
            WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'on_demand_forced') THEN 'on_demand_forced'
            ELSE 'offline'
        END AS runtime_status,
        COALESCE(SUM(sr.viewer_count), 0)::int AS viewers,
        MAX(sr.last_seen_at) AS last_seen_at,
        MAX(sr.last_start_at) AS last_start_at,
        (
            ARRAY_REMOVE(
                ARRAY_AGG(NULLIF(TRIM(sr.last_error), '') ORDER BY sr.updated_at DESC),
                NULL
            )
        )[1] AS last_error
    FROM stream_runtime sr
    JOIN stream_nodes sn ON sn.stream_id = sr.stream_id AND sn.node_id = sr.node_id AND sn.is_enabled = TRUE
    WHERE sr.stream_id = s.id
) rt ON TRUE
`
	if !includeDisabled {
		query += " WHERE s.status = 'active'"
	}
	query += " ORDER BY COALESCE(s.list_order, 0) ASC, s.id DESC"

	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []StreamListItem{}
	for rows.Next() {
		var item StreamListItem
		var lastSeen sql.NullTime
		var lastStart sql.NullTime
		var archiveNodeID sql.NullInt64
		if err := rows.Scan(
			&item.ID,
			&item.Name,
			&item.StreamType,
			&item.BouquetID,
			&item.Bouquet,
			&item.ListOrder,
			&item.Status,
			&item.LogoURL,
			&item.EPGID,
			&item.Notes,
			&item.CreatedAt,
			&item.UpdatedAt,
			&item.DeliveryMode,
			&item.FFmpegProfileID,
			&item.OnDemand,
			&item.OnDemandIdleTimeoutSec,
			&item.ArchiveEnabled,
			&item.ArchiveHours,
			&archiveNodeID,
			&item.SourceCount,
			&item.Running,
			&item.RuntimeStatus,
			&item.RuntimeViewers,
			&lastSeen,
			&lastStart,
			&item.RuntimeError,
		); err != nil {
			return nil, err
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			item.RuntimeLastSeen = &t
		}
		if lastStart.Valid {
			t := lastStart.Time
			item.RuntimeLastStart = &t
		}
		if archiveNodeID.Valid {
			v := archiveNodeID.Int64
			item.ArchiveNodeID = &v
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := r.attachStreamSourceHosts(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

func sourceHostForSearch(raw string) string {
	tokens := sourceSearchTokens(raw)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0]
}

func sourceSearchTokens(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{}
	add := func(value string) {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		out = append(out, value)
	}
	if u, err := url.Parse(raw); err == nil && strings.TrimSpace(u.Host) != "" {
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		port := u.Port()
		add(host)
		if host != "" && port != "" {
			add(host + ":" + port)
		}
		u.User = nil
		if host != "" {
			authority := host
			if port != "" {
				authority = host + ":" + port
			}
			if u.Scheme != "" {
				add(u.Scheme + "://" + authority)
			}
		}
		add(u.String())
		return out
	}
	s := raw
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[at+1:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	add(strings.ToLower(strings.TrimSpace(s)))
	if i := strings.LastIndex(s, ":"); i > 0 {
		add(strings.ToLower(strings.TrimSpace(s[:i])))
	}
	return out
}

func StripIndexM3U8FromSourceURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		nextPath := stripCesboPlayIndexM3U8Path(u.Path)
		if nextPath == u.Path {
			return raw
		}
		u.Path = nextPath
		return u.String()
	}
	return stripCesboPlayIndexM3U8Path(raw)
}

func stripCesboPlayIndexM3U8Path(path string) string {
	if !cesboPlayIndexM3U8Path.MatchString(path) {
		return path
	}
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, "/index.m3u8/") {
		return path[:len(path)-len("index.m3u8/")]
	}
	return path[:len(path)-len("index.m3u8")]
}

func (r *Repository) attachStreamSourceHosts(ctx context.Context, items []StreamListItem) error {
	if len(items) == 0 {
		return nil
	}
	hosts := map[int64][]string{}
	seen := map[int64]map[string]bool{}
	add := func(streamID int64, rawURL string) {
		if streamID <= 0 {
			return
		}
		if seen[streamID] == nil {
			seen[streamID] = map[string]bool{}
		}
		for _, token := range sourceSearchTokens(rawURL) {
			if token == "" || seen[streamID][token] {
				continue
			}
			seen[streamID][token] = true
			hosts[streamID] = append(hosts[streamID], token)
		}
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT stream_id, source_url
FROM stream_sources
WHERE TRIM(COALESCE(source_url, '')) <> ''
`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var streamID int64
		var sourceURL string
		if err := rows.Scan(&streamID, &sourceURL); err != nil {
			return err
		}
		add(streamID, sourceURL)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	ovRows, err := r.db.QueryContext(ctx, `
SELECT stream_id, source_url
FROM stream_node_source_overrides
WHERE is_active = TRUE
  AND TRIM(COALESCE(source_url, '')) <> ''
`)
	if err != nil {
		return err
	}
	defer ovRows.Close()
	for ovRows.Next() {
		var streamID int64
		var sourceURL string
		if err := ovRows.Scan(&streamID, &sourceURL); err != nil {
			return err
		}
		add(streamID, sourceURL)
	}
	if err := ovRows.Err(); err != nil {
		return err
	}
	for i := range items {
		if hs := hosts[items[i].ID]; len(hs) > 0 {
			items[i].SourceHosts = strings.Join(hs, " ")
		}
	}
	return nil
}

func (r *Repository) CreateStream(ctx context.Context, in Stream) (Stream, error) {
	var out Stream
	err := r.db.QueryRowContext(ctx, `
INSERT INTO streams (name, stream_type, bouquet_id, list_order, status, logo_url, epg_id, notes, created_at, updated_at)
VALUES ($1,$2,$3,(SELECT COALESCE(MAX(list_order), 0) + 1 FROM streams),$4,$5,$6,$7,NOW(),NOW())
RETURNING id, name, stream_type, bouquet_id, COALESCE(list_order, 0), status, logo_url, epg_id, notes, created_at, updated_at
`, in.Name, in.StreamType, in.BouquetID, in.Status, in.LogoURL, in.EPGID, in.Notes).Scan(
		&out.ID, &out.Name, &out.StreamType, &out.BouquetID, &out.ListOrder, &out.Status, &out.LogoURL, &out.EPGID, &out.Notes, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Stream{}, err
	}
	return out, nil
}

func (r *Repository) GetStreamByID(ctx context.Context, id int64) (Stream, error) {
	var out Stream
	err := r.db.QueryRowContext(ctx, `
SELECT s.id, s.name, s.stream_type, s.bouquet_id, COALESCE(b.name, ''), COALESCE(s.list_order, 0), s.status, s.logo_url, s.epg_id, s.notes, s.created_at, s.updated_at
FROM streams s
JOIN bouquets b ON b.id = s.bouquet_id
WHERE s.id = $1
`, id).Scan(
		&out.ID, &out.Name, &out.StreamType, &out.BouquetID, &out.Bouquet, &out.ListOrder, &out.Status, &out.LogoURL, &out.EPGID, &out.Notes, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Stream{}, err
	}
	return out, nil
}

func (r *Repository) MapStreamNotes(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, COALESCE(notes, '')
FROM streams
WHERE id = ANY($1)
`, pqInt64Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var notes string
		if err := rows.Scan(&id, &notes); err != nil {
			return nil, err
		}
		out[id] = notes
	}
	return out, rows.Err()
}

func (r *Repository) GetStreamByExactSourceURL(ctx context.Context, sourceURL string) (Stream, error) {
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return Stream{}, sql.ErrNoRows
	}
	var out Stream
	err := r.db.QueryRowContext(ctx, `
SELECT s.id, s.name, s.stream_type, s.bouquet_id, COALESCE(b.name, ''), COALESCE(s.list_order, 0), s.status, s.logo_url, s.epg_id, s.notes, s.created_at, s.updated_at
FROM stream_sources ss
JOIN streams s ON s.id = ss.stream_id
JOIN bouquets b ON b.id = s.bouquet_id
WHERE TRIM(ss.source_url) = $1
ORDER BY s.updated_at DESC, s.id DESC
LIMIT 1
`, sourceURL).Scan(
		&out.ID, &out.Name, &out.StreamType, &out.BouquetID, &out.Bouquet, &out.ListOrder, &out.Status, &out.LogoURL, &out.EPGID, &out.Notes, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return Stream{}, err
	}
	return out, nil
}

func (r *Repository) UpdateStream(ctx context.Context, in Stream) error {
	_, err := r.db.ExecContext(ctx, `
UPDATE streams
SET name = $2,
    stream_type = $3,
    bouquet_id = $4,
    status = $5,
    logo_url = $6,
    epg_id = $7,
    notes = $8,
    updated_at = NOW()
WHERE id = $1
`, in.ID, in.Name, in.StreamType, in.BouquetID, in.Status, in.LogoURL, in.EPGID, in.Notes)
	return err
}

func (r *Repository) UpdateStreamsStatusByBouquet(ctx context.Context, bouquetID int64, status string) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `
UPDATE streams
SET status = $2,
    updated_at = NOW()
WHERE bouquet_id = $1
  AND status <> $2
RETURNING id
`, bouquetID, strings.ToLower(strings.TrimSpace(status)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	updated := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		updated = append(updated, id)
	}
	return updated, rows.Err()
}

func (r *Repository) DeleteStream(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM streams WHERE id = $1`, id)
	return err
}

func (r *Repository) ReorderStreams(ctx context.Context, orderedIDs []int64) error {
	if len(orderedIDs) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for i, id := range orderedIDs {
		if id <= 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
UPDATE streams
SET list_order = $2,
    updated_at = NOW()
WHERE id = $1
`, id, i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ApplyBouquetStreamOrder puts leadingIDs first, in that order, then the other
// streams of the bouquet in their previous order. Playlist order follows
// streams.list_order, and bouquet_items when that bouquet uses an explicit map.
func (r *Repository) ApplyBouquetStreamOrder(ctx context.Context, bouquetID int64, leadingIDs []int64) (int, error) {
	if bouquetID <= 0 {
		return 0, fmt.Errorf("invalid bouquet")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
SELECT id
FROM streams
WHERE bouquet_id = $1
ORDER BY COALESCE(list_order, 0) ASC, id ASC
`, bouquetID)
	if err != nil {
		return 0, err
	}
	existing := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		existing = append(existing, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	ordered := mergeBouquetStreamOrder(existing, leadingIDs)
	for i, id := range ordered {
		if _, err := tx.ExecContext(ctx, `
UPDATE streams
SET list_order = $2,
    updated_at = NOW()
WHERE id = $1 AND bouquet_id = $3
`, id, i+1, bouquetID); err != nil {
			return 0, err
		}
	}

	itemRows, err := tx.QueryContext(ctx, `
SELECT id, bouquet_id, content_type, content_id
FROM bouquet_items
WHERE bouquet_id = $1
ORDER BY id ASC
`, bouquetID)
	if err != nil {
		return 0, err
	}
	items := make([]BouquetItem, 0)
	for itemRows.Next() {
		var item BouquetItem
		if err := itemRows.Scan(&item.ID, &item.BouquetID, &item.ContentType, &item.ContentID); err != nil {
			itemRows.Close()
			return 0, err
		}
		items = append(items, item)
	}
	if err := itemRows.Err(); err != nil {
		itemRows.Close()
		return 0, err
	}
	itemRows.Close()

	if len(items) > 0 {
		merged := mergeBouquetItemOrder(items, ordered)
		if !sameBouquetItemOrder(items, merged) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM bouquet_items WHERE bouquet_id = $1`, bouquetID); err != nil {
				return 0, err
			}
			for _, item := range merged {
				if _, err := tx.ExecContext(ctx, `
INSERT INTO bouquet_items (bouquet_id, content_type, content_id)
VALUES ($1, $2, $3)
`, bouquetID, item.ContentType, item.ContentID); err != nil {
					return 0, err
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ordered), nil
}

func mergeBouquetStreamOrder(existingIDs []int64, leadingIDs []int64) []int64 {
	inBouquet := make(map[int64]struct{}, len(existingIDs))
	for _, id := range existingIDs {
		if id > 0 {
			inBouquet[id] = struct{}{}
		}
	}
	seen := make(map[int64]struct{}, len(existingIDs))
	out := make([]int64, 0, len(existingIDs))
	for _, id := range leadingIDs {
		if id <= 0 {
			continue
		}
		if _, ok := inBouquet[id]; !ok {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range existingIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func mergeBouquetItemOrder(items []BouquetItem, streamOrder []int64) []BouquetItem {
	byContent := make(map[int64]BouquetItem, len(items))
	for _, item := range items {
		if _, ok := byContent[item.ContentID]; ok {
			continue
		}
		byContent[item.ContentID] = item
	}
	used := make(map[int64]struct{}, len(items))
	out := make([]BouquetItem, 0, len(items))
	for _, id := range streamOrder {
		item, ok := byContent[id]
		if !ok {
			continue
		}
		if _, already := used[id]; already {
			continue
		}
		used[id] = struct{}{}
		out = append(out, item)
	}
	for _, item := range items {
		if _, already := used[item.ContentID]; already {
			continue
		}
		used[item.ContentID] = struct{}{}
		out = append(out, item)
	}
	return out
}

func sameBouquetItemOrder(a []BouquetItem, b []BouquetItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ContentType != b[i].ContentType || a[i].ContentID != b[i].ContentID {
			return false
		}
	}
	return true
}

func (r *Repository) ReplaceStreamSources(ctx context.Context, streamID int64, sources []StreamSource) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM stream_sources WHERE stream_id = $1`, streamID); err != nil {
		return err
	}
	for _, src := range sources {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO stream_sources (stream_id, source_url, priority, is_active, source_type, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,NOW(),NOW())
`, streamID, src.SourceURL, src.Priority, src.IsActive, src.SourceType); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) UpsertStreamSource(ctx context.Context, streamID int64, sourceURL string, sourceType string) error {
	sourceURL = strings.TrimSpace(sourceURL)
	sourceType = strings.TrimSpace(sourceType)
	if streamID <= 0 || sourceURL == "" {
		return fmt.Errorf("invalid stream source")
	}
	if sourceType == "" {
		sourceType = "http"
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var existingID int64
	err = tx.QueryRowContext(ctx, `
SELECT id
FROM stream_sources
WHERE stream_id = $1
  AND TRIM(source_url) = $2
ORDER BY id DESC
LIMIT 1
`, streamID, sourceURL).Scan(&existingID)
	if err == nil && existingID > 0 {
		if _, err := tx.ExecContext(ctx, `
UPDATE stream_sources
SET is_active = TRUE,
    source_type = $2,
    updated_at = NOW()
WHERE id = $1
`, existingID, sourceType); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	nextPriority := 1
	_ = tx.QueryRowContext(ctx, `
SELECT COALESCE(MAX(priority), 0) + 1
FROM stream_sources
WHERE stream_id = $1
`, streamID).Scan(&nextPriority)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO stream_sources (stream_id, source_url, priority, is_active, source_type, created_at, updated_at)
VALUES ($1,$2,$3,TRUE,$4,NOW(),NOW())
`, streamID, sourceURL, nextPriority, sourceType); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) UpsertStreamNodeSourceOverride(ctx context.Context, streamID, nodeID int64, sourceURL, sourceType string, isActive bool) error {
	sourceURL = strings.TrimSpace(sourceURL)
	sourceType = strings.TrimSpace(sourceType)
	if streamID <= 0 || nodeID <= 0 || sourceURL == "" {
		return fmt.Errorf("invalid node source override")
	}
	if sourceType == "" {
		sourceType = "http"
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO stream_node_source_overrides (stream_id, node_id, source_url, source_type, is_active, created_at, updated_at)
VALUES ($1,$2,$3,$4,$5,NOW(),NOW())
ON CONFLICT (stream_id, node_id) DO UPDATE SET
    source_url = EXCLUDED.source_url,
    source_type = EXCLUDED.source_type,
    is_active = EXCLUDED.is_active,
    updated_at = NOW()
`, streamID, nodeID, sourceURL, sourceType, isActive)
	return err
}

func (r *Repository) ListStreamNodeSourceOverrides(ctx context.Context, streamID int64) ([]StreamNodeSourceOverride, error) {
	if streamID <= 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, stream_id, node_id, source_url, source_type, is_active, created_at, updated_at
FROM stream_node_source_overrides
WHERE stream_id = $1
ORDER BY node_id ASC, id ASC
`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamNodeSourceOverride{}
	for rows.Next() {
		var item StreamNodeSourceOverride
		if err := rows.Scan(&item.ID, &item.StreamID, &item.NodeID, &item.SourceURL, &item.SourceType, &item.IsActive, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) DeleteStreamNodeSourceOverride(ctx context.Context, streamID, nodeID int64) error {
	if streamID <= 0 || nodeID <= 0 {
		return fmt.Errorf("invalid node source override")
	}
	_, err := r.db.ExecContext(ctx, `
DELETE FROM stream_node_source_overrides
WHERE stream_id = $1 AND node_id = $2
`, streamID, nodeID)
	return err
}

func (r *Repository) GetActiveStreamNodeSourceOverride(ctx context.Context, streamID, nodeID int64) (StreamNodeSourceOverride, bool, error) {
	if streamID <= 0 || nodeID <= 0 {
		return StreamNodeSourceOverride{}, false, nil
	}
	var out StreamNodeSourceOverride
	err := r.db.QueryRowContext(ctx, `
SELECT id, stream_id, node_id, source_url, source_type, is_active, created_at, updated_at
FROM stream_node_source_overrides
WHERE stream_id = $1 AND node_id = $2 AND is_active = TRUE
LIMIT 1
`, streamID, nodeID).Scan(
		&out.ID,
		&out.StreamID,
		&out.NodeID,
		&out.SourceURL,
		&out.SourceType,
		&out.IsActive,
		&out.CreatedAt,
		&out.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return StreamNodeSourceOverride{}, false, nil
	}
	if err != nil {
		return StreamNodeSourceOverride{}, false, err
	}
	return out, true, nil
}

func (r *Repository) ListStreamSources(ctx context.Context, streamID int64) ([]StreamSource, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT ss.id, ss.stream_id, ss.source_url, ss.priority, ss.is_active, ss.source_type, ss.created_at, ss.updated_at,
       COALESCE(p.status, ''), COALESCE(p.width, 0), COALESCE(p.height, 0), COALESCE(p.error_text, ''), p.checked_at
FROM stream_sources ss
LEFT JOIN stream_source_probes p ON p.source_id = ss.id
WHERE ss.stream_id = $1
ORDER BY ss.priority ASC, ss.id ASC
`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamSource{}
	for rows.Next() {
		var item StreamSource
		var checkedAt sql.NullTime
		if err := rows.Scan(
			&item.ID, &item.StreamID, &item.SourceURL, &item.Priority, &item.IsActive, &item.SourceType, &item.CreatedAt, &item.UpdatedAt,
			&item.ProbeStatus, &item.ProbeWidth, &item.ProbeHeight, &item.ProbeError, &checkedAt,
		); err != nil {
			return nil, err
		}
		if checkedAt.Valid {
			t := checkedAt.Time.UTC()
			item.ProbeCheckedAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) UpsertStreamSourceProbe(ctx context.Context, in StreamSourceProbeInput) error {
	if in.SourceID <= 0 || in.StreamID <= 0 {
		return nil
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	switch status {
	case "ok", "dead", "timeout":
	default:
		return nil
	}
	if in.Width < 0 {
		in.Width = 0
	}
	if in.Height < 0 {
		in.Height = 0
	}
	if in.Width > 8000 {
		in.Width = 8000
	}
	if in.Height > 8000 {
		in.Height = 8000
	}
	errText := strings.TrimSpace(in.Error)
	if len(errText) > 80 {
		errText = errText[:80]
	}
	checkedAt := in.CheckedAt.UTC()
	if checkedAt.IsZero() {
		checkedAt = time.Now().UTC()
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO stream_source_probes (source_id, stream_id, status, width, height, error_text, checked_at)
SELECT id, stream_id, $2, $3, $4, $5, $6
FROM stream_sources
WHERE id = $1 AND stream_id = $7
ON CONFLICT (source_id) DO UPDATE
SET status = EXCLUDED.status,
    width = EXCLUDED.width,
    height = EXCLUDED.height,
    error_text = EXCLUDED.error_text,
    checked_at = EXCLUDED.checked_at,
    stream_id = EXCLUDED.stream_id
WHERE stream_source_probes.checked_at <= EXCLUDED.checked_at
`, in.SourceID, status, in.Width, in.Height, errText, checkedAt, in.StreamID)
	return err
}

func (r *Repository) UpsertStreamSettings(ctx context.Context, in StreamSettings) error {
	var customHeaders any
	if len(in.CustomHeaders) > 0 {
		raw, err := json.Marshal(in.CustomHeaders)
		if err != nil {
			return err
		}
		customHeaders = string(raw)
	}
	userAgent := strings.TrimSpace(in.UserAgent)
	httpReferrer := strings.TrimSpace(in.HTTPReferrer)
	ffmpegProfileID := strings.TrimSpace(in.FFmpegProfileID)
	scheduled := strings.TrimSpace(in.ScheduledRestartTime)
	scheduledDays := joinScheduledRestartDaysCSV(in.ScheduledRestartDays)
	_, err := r.db.ExecContext(ctx, `
INSERT INTO stream_settings (
    stream_id, delivery_mode, on_demand, use_cache, restart_on_fail,
    ffmpeg_profile_id, on_demand_idle_timeout_sec, scheduled_restart_enabled, scheduled_restart_time, scheduled_restart_days, probe_timeout_sec,
    read_timeout_sec, user_agent, http_referrer, custom_headers_json, archive_enabled, archive_hours, archive_node_id, created_at, updated_at
)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),$11,$12,NULLIF($13,''),NULLIF($14,''),$15::jsonb,$16,$17,$18,NOW(),NOW())
ON CONFLICT (stream_id) DO UPDATE
SET delivery_mode = EXCLUDED.delivery_mode,
    on_demand = EXCLUDED.on_demand,
    use_cache = EXCLUDED.use_cache,
    restart_on_fail = EXCLUDED.restart_on_fail,
    ffmpeg_profile_id = EXCLUDED.ffmpeg_profile_id,
    on_demand_idle_timeout_sec = EXCLUDED.on_demand_idle_timeout_sec,
    scheduled_restart_enabled = EXCLUDED.scheduled_restart_enabled,
    scheduled_restart_time = EXCLUDED.scheduled_restart_time,
    scheduled_restart_days = EXCLUDED.scheduled_restart_days,
    probe_timeout_sec = EXCLUDED.probe_timeout_sec,
    read_timeout_sec = EXCLUDED.read_timeout_sec,
    user_agent = EXCLUDED.user_agent,
    http_referrer = EXCLUDED.http_referrer,
    custom_headers_json = EXCLUDED.custom_headers_json,
    archive_enabled = EXCLUDED.archive_enabled,
    archive_hours = EXCLUDED.archive_hours,
    archive_node_id = EXCLUDED.archive_node_id,
    updated_at = NOW()
`, in.StreamID, in.DeliveryMode, in.OnDemand, in.UseCache, in.RestartOnFail, ffmpegProfileID, in.OnDemandIdleTimeoutSec, in.ScheduledRestartEnabled, scheduled, scheduledDays, in.ProbeTimeoutSec, in.ReadTimeoutSec, userAgent, httpReferrer, customHeaders, in.ArchiveEnabled, in.ArchiveHours, in.ArchiveNodeID)
	return err
}

func (r *Repository) GetStreamSettings(ctx context.Context, streamID int64) (StreamSettings, error) {
	var out StreamSettings
	var scheduled sql.NullString
	var scheduledDays sql.NullString
	var userAgent sql.NullString
	var httpRef sql.NullString
	var rawHeaders []byte
	var archiveNodeID sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
SELECT id, stream_id, delivery_mode, on_demand, COALESCE(on_demand_idle_timeout_sec, 0), use_cache, restart_on_fail, COALESCE(ffmpeg_profile_id, ''),
       scheduled_restart_enabled, scheduled_restart_time, scheduled_restart_days, probe_timeout_sec, read_timeout_sec,
       user_agent, http_referrer, custom_headers_json, COALESCE(archive_enabled, FALSE), COALESCE(archive_hours, 0), archive_node_id, created_at, updated_at
FROM stream_settings
WHERE stream_id = $1
`, streamID).Scan(
		&out.ID, &out.StreamID, &out.DeliveryMode, &out.OnDemand, &out.OnDemandIdleTimeoutSec, &out.UseCache, &out.RestartOnFail, &out.FFmpegProfileID,
		&out.ScheduledRestartEnabled, &scheduled, &scheduledDays, &out.ProbeTimeoutSec, &out.ReadTimeoutSec, &userAgent, &httpRef, &rawHeaders,
		&out.ArchiveEnabled, &out.ArchiveHours, &archiveNodeID, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return StreamSettings{}, err
	}
	if scheduled.Valid {
		out.ScheduledRestartTime = scheduled.String
	}
	if scheduledDays.Valid {
		out.ScheduledRestartDays = parseScheduledRestartDaysCSV(scheduledDays.String)
	}
	if userAgent.Valid {
		out.UserAgent = userAgent.String
	}
	if httpRef.Valid {
		out.HTTPReferrer = httpRef.String
	}
	if len(rawHeaders) > 0 {
		_ = json.Unmarshal(rawHeaders, &out.CustomHeaders)
	}
	if archiveNodeID.Valid {
		v := archiveNodeID.Int64
		out.ArchiveNodeID = &v
	}
	return out, nil
}

func (r *Repository) ListArchiveStreamIDsByLBNodeID(ctx context.Context, lbNodeID int64) ([]int64, error) {
	if lbNodeID <= 0 {
		return nil, fmt.Errorf("lb node id is required")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT s.id
FROM streams s
JOIN stream_settings ss ON ss.stream_id = s.id
WHERE LOWER(s.status) = 'active'
  AND COALESCE(ss.archive_enabled, FALSE) = TRUE
  AND ss.archive_node_id = $1
  AND EXISTS (
      SELECT 1 FROM stream_sources src
      WHERE src.stream_id = s.id AND src.is_active = TRUE AND TRIM(src.source_url) <> ''
  )
ORDER BY s.id ASC
`, lbNodeID)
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
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (r *Repository) ReplaceStreamNodes(ctx context.Context, streamID int64, nodes []StreamNode) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM stream_nodes WHERE stream_id = $1`, streamID); err != nil {
		return err
	}
	for _, node := range nodes {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO stream_nodes (stream_id, node_id, role, is_enabled, created_at)
VALUES ($1,$2,$3,$4,NOW())
ON CONFLICT (stream_id, node_id) DO UPDATE
SET role = EXCLUDED.role,
    is_enabled = EXCLUDED.is_enabled
`, streamID, node.NodeID, node.Role, node.IsEnabled); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM stream_runtime
WHERE stream_id = $1
  AND node_id NOT IN (
      SELECT node_id FROM stream_nodes WHERE stream_id = $1 AND is_enabled = TRUE
  )
`, streamID); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *Repository) ListStreamNodes(ctx context.Context, streamID int64) ([]StreamNode, error) {
	byStream, err := r.ListStreamNodesByStreamIDs(ctx, []int64{streamID})
	if err != nil {
		return nil, err
	}
	if nodes := byStream[streamID]; nodes != nil {
		return nodes, nil
	}
	return []StreamNode{}, nil
}

func (r *Repository) ListStreamNodesByStreamIDs(ctx context.Context, streamIDs []int64) (map[int64][]StreamNode, error) {
	out := map[int64][]StreamNode{}
	if len(streamIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT sn.id, sn.stream_id, sn.node_id, COALESCE(n.name, ''), sn.role, sn.is_enabled, sn.created_at
FROM stream_nodes sn
JOIN lb_nodes n ON n.id = sn.node_id
WHERE sn.stream_id = ANY($1::bigint[])
ORDER BY sn.stream_id ASC, CASE WHEN sn.role = 'primary' THEN 0 ELSE 1 END, sn.id ASC
`, pqInt64Array(streamIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item StreamNode
		if err := rows.Scan(&item.ID, &item.StreamID, &item.NodeID, &item.NodeName, &item.Role, &item.IsEnabled, &item.CreatedAt); err != nil {
			return nil, err
		}
		out[item.StreamID] = append(out[item.StreamID], item)
	}
	return out, rows.Err()
}

func (r *Repository) ListStreamRuntime(ctx context.Context, streamID int64) ([]StreamRuntime, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT sr.id, sr.stream_id, sr.node_id, COALESCE(n.name, ''), sr.current_source_id,
       COALESCE(sno.source_url, ss.source_url, ''),
       sr.is_running, sr.runtime_status, sr.last_ok_at, sr.last_output_at, sr.restart_count, sr.source_fail_count, sr.last_switch_at,
       sr.last_start_at, sr.last_stop_at, sr.last_error, sr.last_seen_at,
       sr.viewer_count, sr.updated_at
FROM stream_runtime sr
JOIN lb_nodes n ON n.id = sr.node_id
LEFT JOIN stream_node_source_overrides sno
       ON sno.id = sr.current_source_id
      AND sno.stream_id = sr.stream_id
      AND sno.node_id = sr.node_id
LEFT JOIN stream_sources ss ON ss.id = sr.current_source_id
JOIN stream_nodes sn_assign
  ON sn_assign.stream_id = sr.stream_id
 AND sn_assign.node_id = sr.node_id
 AND sn_assign.is_enabled = TRUE
WHERE sr.stream_id = $1
ORDER BY sr.updated_at DESC, sr.id DESC
`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StreamRuntime{}
	for rows.Next() {
		var item StreamRuntime
		var currentSource sql.NullInt64
		var lastStart sql.NullTime
		var lastStop sql.NullTime
		var lastSeen sql.NullTime
		var lastOK sql.NullTime
		var lastOutput sql.NullTime
		var lastSwitch sql.NullTime
		if err := rows.Scan(
			&item.ID, &item.StreamID, &item.NodeID, &item.NodeName, &currentSource, &item.CurrentSource,
			&item.IsRunning, &item.RuntimeStatus, &lastOK, &lastOutput, &item.RestartCount, &item.SourceFailCount, &lastSwitch,
			&lastStart, &lastStop, &item.LastError, &lastSeen,
			&item.ViewerCount, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		if currentSource.Valid {
			v := currentSource.Int64
			item.CurrentSourceID = &v
		}
		if lastStart.Valid {
			t := lastStart.Time
			item.LastStartAt = &t
		}
		if lastStop.Valid {
			t := lastStop.Time
			item.LastStopAt = &t
		}
		if lastSeen.Valid {
			t := lastSeen.Time
			item.LastSeenAt = &t
		}
		if lastOK.Valid {
			t := lastOK.Time
			item.LastOKAt = &t
		}
		if lastOutput.Valid {
			t := lastOutput.Time
			item.LastOutputAt = &t
		}
		if lastSwitch.Valid {
			t := lastSwitch.Time
			item.LastSwitchAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) ReplaceStreamRuntime(ctx context.Context, streamID int64, rows []StreamRuntimeInput) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM stream_runtime WHERE stream_id = $1`, streamID); err != nil {
		return err
	}
	for _, row := range rows {
		if row.NodeID <= 0 {
			continue
		}
		runtimeStatus := strings.ToLower(strings.TrimSpace(row.RuntimeStatus))
		if runtimeStatus == "" {
			if row.IsRunning {
				runtimeStatus = "running"
			} else {
				runtimeStatus = "offline"
			}
		}
		var (
			lastStart any
			lastStop  any
			lastSeen  any
		)
		if row.IsRunning || runtimeStatus == "running" {
			lastStart = time.Now().UTC()
			if row.LastSeenAt != nil {
				lastSeen = row.LastSeenAt.UTC()
			} else {
				lastSeen = time.Now().UTC()
			}
		} else {
			lastStop = time.Now().UTC()
			if row.LastSeenAt != nil {
				lastSeen = row.LastSeenAt.UTC()
			}
		}
		lastSwitchAt := row.LastSwitchAt
		currentSourceID := row.CurrentSourceID
		if currentSourceID != nil && *currentSourceID > 0 {
			var exists bool
			if err := tx.QueryRowContext(ctx, `
SELECT EXISTS(
    SELECT 1
    FROM stream_sources
    WHERE id = $1
      AND stream_id = $2
)
`, *currentSourceID, streamID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				currentSourceID = nil
			}
		}
		if lastSwitchAt == nil && currentSourceID != nil && *currentSourceID > 0 {
			now := time.Now().UTC()
			lastSwitchAt = &now
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO stream_runtime (
    stream_id, node_id, current_source_id, is_running, runtime_status, last_ok_at, last_output_at, restart_count, source_fail_count, last_switch_at,
    last_start_at, last_stop_at, last_error, last_seen_at, viewer_count, updated_at
)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,0,NOW())
`, streamID, row.NodeID, currentSourceID, row.IsRunning || runtimeStatus == "running", runtimeStatus, row.LastOKAt, row.LastOutputAt, row.RestartCount, row.SourceFailCount, lastSwitchAt, lastStart, lastStop, strings.TrimSpace(row.LastError), lastSeen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repository) EnsureDefaultStreamSettings(ctx context.Context, streamID int64) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO stream_settings (
    stream_id, delivery_mode, on_demand, use_cache, restart_on_fail,
    ffmpeg_profile_id, on_demand_idle_timeout_sec, scheduled_restart_enabled, scheduled_restart_time, scheduled_restart_days, probe_timeout_sec,
    read_timeout_sec, user_agent, http_referrer, custom_headers_json, created_at, updated_at
)
VALUES ($1, 'direct', FALSE, FALSE, TRUE, '', 0, FALSE, NULL, NULL, 5, 10, NULL, NULL, NULL, NOW(), NOW())
ON CONFLICT (stream_id) DO NOTHING
`, streamID)
	return err
}

func parseScheduledRestartDaysCSV(raw string) []string {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		day := strings.ToLower(strings.TrimSpace(part))
		if day == "" || seen[day] {
			continue
		}
		seen[day] = true
		out = append(out, day)
	}
	return out
}

func joinScheduledRestartDaysCSV(days []string) string {
	if len(days) == 0 {
		return ""
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(days))
	for _, day := range days {
		normalized := strings.ToLower(strings.TrimSpace(day))
		if normalized == "" || seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	return strings.Join(out, ",")
}

func (r *Repository) UpsertNodeStreamRuntime(ctx context.Context, nodeID int64, in StreamRuntimeInput, streamID int64) error {
	if nodeID <= 0 || streamID <= 0 {
		return fmt.Errorf("invalid node or stream id")
	}
	var assigned bool
	if err := r.db.QueryRowContext(ctx, `
SELECT EXISTS(
    SELECT 1
    FROM stream_nodes
    WHERE stream_id = $1
      AND node_id = $2
      AND is_enabled = TRUE
)
`, streamID, nodeID).Scan(&assigned); err != nil {
		return err
	}
	if !assigned {
		_, err := r.db.ExecContext(ctx, `DELETE FROM stream_runtime WHERE stream_id = $1 AND node_id = $2`, streamID, nodeID)
		return err
	}
	runtimeStatus := strings.ToLower(strings.TrimSpace(in.RuntimeStatus))
	if runtimeStatus == "" {
		if in.IsRunning {
			runtimeStatus = "running"
		} else {
			runtimeStatus = "offline"
		}
	}
	isRunning := in.IsRunning || runtimeStatus == "running"
	currentSourceID := in.CurrentSourceID
	if currentSourceID != nil && *currentSourceID > 0 {
		var exists bool
		if err := r.db.QueryRowContext(ctx, `
SELECT EXISTS(
    SELECT 1
    FROM stream_sources
    WHERE id = $1
      AND stream_id = $2
)
`, *currentSourceID, streamID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			currentSourceID = nil
		}
	}
	lastSwitchAt := in.LastSwitchAt
	if lastSwitchAt == nil && currentSourceID != nil && *currentSourceID > 0 {
		now := time.Now().UTC()
		lastSwitchAt = &now
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO stream_runtime (
    stream_id, node_id, current_source_id, is_running, runtime_status, last_ok_at, last_output_at, restart_count, source_fail_count, last_switch_at,
    last_start_at, last_stop_at, last_error, last_seen_at, viewer_count, updated_at
)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,
        CASE WHEN $4 THEN NOW() ELSE NULL END,
        CASE WHEN $4 THEN NULL ELSE NOW() END,
        $11,$12,0,NOW())
ON CONFLICT (stream_id, node_id) DO UPDATE SET
    current_source_id = EXCLUDED.current_source_id,
    is_running = EXCLUDED.is_running,
    runtime_status = EXCLUDED.runtime_status,
    last_ok_at = EXCLUDED.last_ok_at,
    last_output_at = EXCLUDED.last_output_at,
    restart_count = EXCLUDED.restart_count,
    source_fail_count = EXCLUDED.source_fail_count,
    last_switch_at = CASE
        WHEN stream_runtime.current_source_id IS DISTINCT FROM EXCLUDED.current_source_id AND EXCLUDED.current_source_id IS NOT NULL
            THEN COALESCE(EXCLUDED.last_switch_at, NOW())
        ELSE COALESCE(EXCLUDED.last_switch_at, stream_runtime.last_switch_at)
    END,
    last_start_at = CASE
        WHEN EXCLUDED.is_running
             AND (COALESCE(stream_runtime.is_running, FALSE) = FALSE OR stream_runtime.last_start_at IS NULL)
            THEN NOW()
        ELSE stream_runtime.last_start_at
    END,
    last_stop_at = CASE
        WHEN EXCLUDED.is_running THEN stream_runtime.last_stop_at
        WHEN COALESCE(stream_runtime.is_running, FALSE) = TRUE THEN NOW()
        ELSE stream_runtime.last_stop_at
    END,
    last_error = EXCLUDED.last_error,
    last_seen_at = EXCLUDED.last_seen_at,
    updated_at = NOW()
`, streamID, nodeID, currentSourceID, isRunning, runtimeStatus, in.LastOKAt, in.LastOutputAt, in.RestartCount, in.SourceFailCount, lastSwitchAt, strings.TrimSpace(in.LastError), in.LastSeenAt)
	return err
}

func (r *Repository) MarkNodeRuntimeOfflineExcept(ctx context.Context, nodeID int64, keepStreamIDs []int64, reason string) error {
	if nodeID <= 0 {
		return fmt.Errorf("invalid node id")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "no runtime heartbeat"
	}
	if _, err := r.db.ExecContext(ctx, `
DELETE FROM stream_runtime sr
WHERE sr.node_id = $1
  AND NOT EXISTS (
      SELECT 1
      FROM stream_nodes sn
      WHERE sn.stream_id = sr.stream_id
        AND sn.node_id = sr.node_id
        AND sn.is_enabled = TRUE
  )
`, nodeID); err != nil {
		return err
	}
	if len(keepStreamIDs) == 0 {
		_, err := r.db.ExecContext(ctx, `
UPDATE stream_runtime
SET is_running = FALSE,
    runtime_status = 'offline',
    last_error = $2,
    last_stop_at = NOW(),
    updated_at = NOW()
WHERE node_id = $1
  AND EXISTS (
      SELECT 1
      FROM stream_nodes sn
      WHERE sn.stream_id = stream_runtime.stream_id
        AND sn.node_id = stream_runtime.node_id
        AND sn.is_enabled = TRUE
  )
`, nodeID, reason)
		return err
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE stream_runtime
SET is_running = FALSE,
    runtime_status = 'offline',
    last_error = $3,
    last_stop_at = NOW(),
    updated_at = NOW()
WHERE node_id = $1
  AND stream_id <> ALL($2::bigint[])
  AND EXISTS (
      SELECT 1
      FROM stream_nodes sn
      WHERE sn.stream_id = stream_runtime.stream_id
        AND sn.node_id = stream_runtime.node_id
        AND sn.is_enabled = TRUE
  )
`, nodeID, pqInt64Array(keepStreamIDs), reason)
	return err
}

func (r *Repository) ValidateLBNodeIDs(ctx context.Context, nodeIDs []int64) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id
FROM lb_nodes
WHERE id = ANY($1::bigint[])
`, pqInt64Array(nodeIDs))
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		seen[id] = true
	}
	for _, id := range nodeIDs {
		if !seen[id] {
			return fmt.Errorf("invalid node_id: %d", id)
		}
	}
	return nil
}

func (r *Repository) ListAutoStartStreamIDsByLBName(ctx context.Context, lbName string) ([]int64, error) {
	lbName = strings.TrimSpace(lbName)
	if lbName == "" {
		return nil, fmt.Errorf("lb name is required")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT s.id
FROM streams s
JOIN stream_nodes sn ON sn.stream_id = s.id
JOIN lb_nodes n ON n.id = sn.node_id
LEFT JOIN stream_settings ss ON ss.stream_id = s.id
WHERE LOWER(n.name) = LOWER($1)
  AND sn.is_enabled = TRUE
  AND LOWER(s.status) = 'active'
  AND COALESCE(ss.on_demand, FALSE) = FALSE
  AND EXISTS (
      SELECT 1
      FROM stream_sources src
      WHERE src.stream_id = s.id
        AND src.is_active = TRUE
        AND TRIM(src.source_url) <> ''
  )
ORDER BY s.id ASC
`, lbName)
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
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (r *Repository) ListAutoStartStreamIDsByLBNodeID(ctx context.Context, lbNodeID int64) ([]int64, error) {
	if lbNodeID <= 0 {
		return nil, fmt.Errorf("lb node id is required")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT s.id
FROM streams s
JOIN stream_nodes sn ON sn.stream_id = s.id
LEFT JOIN stream_settings ss ON ss.stream_id = s.id
WHERE sn.node_id = $1
  AND sn.is_enabled = TRUE
  AND LOWER(s.status) = 'active'
  AND COALESCE(ss.on_demand, FALSE) = FALSE
  AND EXISTS (
      SELECT 1
      FROM stream_sources src
      WHERE src.stream_id = s.id
        AND src.is_active = TRUE
        AND TRIM(src.source_url) <> ''
  )
ORDER BY s.id ASC
`, lbNodeID)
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
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (r *Repository) ListDesiredStreamBuildData(ctx context.Context, streamIDs []int64, lbNodeID int64) (map[int64]DesiredStreamBuildData, error) {
	out := map[int64]DesiredStreamBuildData{}
	if len(streamIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT s.id,
       COALESCE(s.stream_type, ''),
       COALESCE(s.notes, ''),
       COALESCE(b.content_type, ''),
       COALESCE(st.user_agent, ''),
       COALESCE(st.http_referrer, ''),
       COALESCE(st.ffmpeg_profile_id, ''),
       COALESCE(st.on_demand_idle_timeout_sec, 0),
       st.custom_headers_json
FROM streams s
LEFT JOIN bouquets b ON b.id = s.bouquet_id
LEFT JOIN stream_settings st ON st.stream_id = s.id
WHERE s.id = ANY($1::bigint[])
`, pqInt64Array(streamIDs))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item DesiredStreamBuildData
		var rawHeaders []byte
		if err := rows.Scan(
			&item.ID,
			&item.StreamType,
			&item.Notes,
			&item.BouquetType,
			&item.UserAgent,
			&item.HTTPReferrer,
			&item.FFmpegProfileID,
			&item.OnDemandIdleTimeoutSec,
			&rawHeaders,
		); err != nil {
			return nil, err
		}
		item.UserAgent = strings.TrimSpace(item.UserAgent)
		item.HTTPReferrer = strings.TrimSpace(item.HTTPReferrer)
		item.FFmpegProfileID = strings.TrimSpace(item.FFmpegProfileID)
		if len(rawHeaders) > 0 {
			_ = json.Unmarshal(rawHeaders, &item.CustomHeaders)
		}
		if item.CustomHeaders == nil {
			item.CustomHeaders = map[string]string{}
		}
		out[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	srcRows, err := r.db.QueryContext(ctx, `
SELECT id, stream_id, source_url, priority, is_active, source_type, created_at, updated_at
FROM stream_sources
WHERE stream_id = ANY($1::bigint[])
  AND is_active = TRUE
  AND TRIM(source_url) <> ''
ORDER BY stream_id ASC, priority ASC, id ASC
`, pqInt64Array(streamIDs))
	if err != nil {
		return nil, err
	}
	defer srcRows.Close()
	for srcRows.Next() {
		var src StreamSource
		if err := srcRows.Scan(&src.ID, &src.StreamID, &src.SourceURL, &src.Priority, &src.IsActive, &src.SourceType, &src.CreatedAt, &src.UpdatedAt); err != nil {
			return nil, err
		}
		item, ok := out[src.StreamID]
		if !ok {
			continue
		}
		item.Sources = append(item.Sources, src)
		out[src.StreamID] = item
	}
	if err := srcRows.Err(); err != nil {
		return nil, err
	}

	if lbNodeID > 0 {
		ovRows, err := r.db.QueryContext(ctx, `
SELECT stream_id, source_url
FROM stream_node_source_overrides
WHERE node_id = $1
  AND is_active = TRUE
  AND stream_id = ANY($2::bigint[])
  AND TRIM(source_url) <> ''
`, lbNodeID, pqInt64Array(streamIDs))
		if err != nil {
			return nil, err
		}
		defer ovRows.Close()
		for ovRows.Next() {
			var streamID int64
			var sourceURL string
			if err := ovRows.Scan(&streamID, &sourceURL); err != nil {
				return nil, err
			}
			item, ok := out[streamID]
			if !ok {
				continue
			}
			item.OverrideURL = strings.TrimSpace(sourceURL)
			out[streamID] = item
		}
		if err := ovRows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repository) ListSourceBackedStreamIDsByLBName(ctx context.Context, lbName string) ([]int64, error) {
	lbName = strings.TrimSpace(lbName)
	if lbName == "" {
		return nil, fmt.Errorf("lb name is required")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT s.id
FROM streams s
JOIN stream_nodes sn ON sn.stream_id = s.id
JOIN lb_nodes n ON n.id = sn.node_id
WHERE LOWER(n.name) = LOWER($1)
  AND sn.is_enabled = TRUE
  AND LOWER(s.status) = 'active'
  AND EXISTS (
      SELECT 1
      FROM stream_sources src
      WHERE src.stream_id = s.id
        AND src.is_active = TRUE
        AND TRIM(src.source_url) <> ''
  )
ORDER BY s.id ASC
`, lbName)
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
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

func (r *Repository) ListSourceBackedStreamIDsByLBNodeID(ctx context.Context, lbNodeID int64) ([]int64, error) {
	if lbNodeID <= 0 {
		return nil, fmt.Errorf("lb node id is required")
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT DISTINCT s.id
FROM streams s
JOIN stream_nodes sn ON sn.stream_id = s.id
WHERE sn.node_id = $1
  AND sn.is_enabled = TRUE
  AND LOWER(s.status) = 'active'
  AND EXISTS (
      SELECT 1
      FROM stream_sources src
      WHERE src.stream_id = s.id
        AND src.is_active = TRUE
        AND TRIM(src.source_url) <> ''
  )
ORDER BY s.id ASC
`, lbNodeID)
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
		if id > 0 {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

type LBStreamRuntimeCounts struct {
	Total    int `json:"total"`
	Online   int `json:"online"`
	OnDemand int `json:"on_demand"`
	Offline  int `json:"offline"`
}

func (r *Repository) GetLBStreamRuntimeCounts(ctx context.Context, nodeID int64) (LBStreamRuntimeCounts, error) {
	if nodeID <= 0 {
		return LBStreamRuntimeCounts{}, fmt.Errorf("invalid node id")
	}
	var out LBStreamRuntimeCounts
	err := r.db.QueryRowContext(ctx, `
WITH runtime_state AS (
	SELECT
		sr.stream_id,
		bool_or(sr.is_running OR LOWER(COALESCE(sr.runtime_status, '')) IN ('running', 'restarting', 'switching_source')) AS running,
		CASE
			WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'running') THEN 'running'
			WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'restarting') THEN 'restarting'
			WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'switching_source') THEN 'switching_source'
			WHEN bool_or(LOWER(COALESCE(sr.runtime_status, '')) = 'on_demand_forced') THEN 'on_demand_forced'
			ELSE 'offline'
		END AS runtime_status
	FROM stream_runtime sr
	GROUP BY sr.stream_id
),
per_stream AS (
	SELECT
		sn.stream_id,
		CASE
			WHEN COALESCE(rt.running, FALSE) = TRUE OR LOWER(COALESCE(rt.runtime_status, '')) = 'running' THEN 'online'
			WHEN LOWER(COALESCE(rt.runtime_status, '')) = 'on_demand_forced' THEN 'on_demand'
			WHEN COALESCE(ss.on_demand, FALSE) = TRUE THEN 'on_demand'
			ELSE 'offline'
		END AS runtime_state
	FROM stream_nodes sn
	JOIN streams s ON s.id = sn.stream_id
	LEFT JOIN stream_settings ss ON ss.stream_id = s.id
	LEFT JOIN runtime_state rt ON rt.stream_id = sn.stream_id
	WHERE sn.node_id = $1
	  AND sn.is_enabled = TRUE
	  AND LOWER(COALESCE(s.status, '')) = 'active'
)
SELECT
	COUNT(*)::int AS total_assigned,
	COUNT(*) FILTER (WHERE runtime_state = 'online')::int AS online_only,
	COUNT(*) FILTER (WHERE runtime_state = 'on_demand')::int AS on_demand_only
FROM per_stream
`, nodeID).Scan(&out.Total, &out.Online, &out.OnDemand)
	if err != nil {
		return LBStreamRuntimeCounts{}, err
	}
	if out.Total < 0 {
		out.Total = 0
	}
	if out.Online < 0 {
		out.Online = 0
	}
	if out.OnDemand < 0 {
		out.OnDemand = 0
	}
	out.Offline = out.Total - out.Online - out.OnDemand
	if out.Offline < 0 {
		out.Offline = 0
	}
	return out, nil
}

type int64Array []int64

func (a int64Array) Value() (driver.Value, error) {
	if len(a) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, v := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(fmt.Sprintf("%d", v))
	}
	b.WriteByte('}')
	return b.String(), nil
}

func pqInt64Array(v []int64) any {
	return int64Array(v)
}
