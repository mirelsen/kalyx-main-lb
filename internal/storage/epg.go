package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"time"
)

type EPGSource struct {
	ID                   int64      `json:"id"`
	Name                 string     `json:"name"`
	SourceURL            string     `json:"source_url"`
	Enabled              bool       `json:"enabled"`
	ScheduleTimes        string     `json:"schedule_times"`
	FetchTimeoutSec      int        `json:"fetch_timeout_sec"`
	Status               string     `json:"status"`
	LastRunAt            *time.Time `json:"last_run_at,omitempty"`
	LastSuccessAt        *time.Time `json:"last_success_at,omitempty"`
	LastError            string     `json:"last_error,omitempty"`
	LastResultChannels   int        `json:"last_result_channels"`
	LastResultProgrammes int        `json:"last_result_programmes"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

type EPGSettings struct {
	XMLTVShiftHours int       `json:"xmltv_shift_hours"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type EPGImportRun struct {
	ID              int64      `json:"id"`
	SourceID        int64      `json:"source_id"`
	TriggerType     string     `json:"trigger_type"`
	Status          string     `json:"status"`
	Message         string     `json:"message"`
	ChannelsCount   int        `json:"channels_count"`
	ProgrammesCount int        `json:"programmes_count"`
	StartedAt       time.Time  `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
}

type EPGChannel struct {
	ID             int64     `json:"id"`
	SourceID       int64     `json:"source_id"`
	TVGID          string    `json:"tvg_id"`
	DisplayName    string    `json:"display_name"`
	NormalizedName string    `json:"normalized_name"`
	IconURL        string    `json:"icon_url"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type EPGProgrammeInput struct {
	TVGID       string
	Title       string
	Description string
	Category    string
	StartAt     time.Time
	StopAt      time.Time
}

type EPGProgramme struct {
	ID          int64     `json:"id"`
	TVGID       string    `json:"tvg_id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	StartAt     time.Time `json:"start_at"`
	StopAt      time.Time `json:"stop_at"`
}

type EPGMatchStreamItem struct {
	StreamID   int64  `json:"stream_id"`
	StreamName string `json:"stream_name"`
	CurrentEPG string `json:"current_epg_id"`
}

func (r *Repository) ListEPGSources(ctx context.Context) ([]EPGSource, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, source_url, enabled, schedule_times, fetch_timeout_sec, status,
       last_run_at, last_success_at, last_error, last_result_channels, last_result_programmes,
       created_at, updated_at
FROM epg_sources
ORDER BY id DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EPGSource, 0)
	for rows.Next() {
		item, err := scanEPGSourceRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) GetEPGSettings(ctx context.Context) (EPGSettings, error) {
	var out EPGSettings
	if err := r.db.QueryRowContext(ctx, `
INSERT INTO epg_settings (id, xmltv_shift_hours, updated_at)
VALUES (1, 0, NOW())
ON CONFLICT (id) DO NOTHING
RETURNING xmltv_shift_hours, updated_at
`).Scan(&out.XMLTVShiftHours, &out.UpdatedAt); err == nil {
		return out, nil
	}
	if err := r.db.QueryRowContext(ctx, `
SELECT xmltv_shift_hours, updated_at
FROM epg_settings
WHERE id = 1
`).Scan(&out.XMLTVShiftHours, &out.UpdatedAt); err != nil {
		return EPGSettings{}, err
	}
	return out, nil
}

func (r *Repository) UpsertEPGSettings(ctx context.Context, in EPGSettings) (EPGSettings, error) {
	var out EPGSettings
	err := r.db.QueryRowContext(ctx, `
INSERT INTO epg_settings (id, xmltv_shift_hours, updated_at)
VALUES (1, $1, NOW())
ON CONFLICT (id) DO UPDATE
SET xmltv_shift_hours = EXCLUDED.xmltv_shift_hours,
    updated_at = NOW()
RETURNING xmltv_shift_hours, updated_at
`, in.XMLTVShiftHours).Scan(&out.XMLTVShiftHours, &out.UpdatedAt)
	if err != nil {
		return EPGSettings{}, err
	}
	return out, nil
}

func (r *Repository) GetEPGSourceByID(ctx context.Context, id int64) (EPGSource, error) {
	row := r.db.QueryRowContext(ctx, `
SELECT id, name, source_url, enabled, schedule_times, fetch_timeout_sec, status,
       last_run_at, last_success_at, last_error, last_result_channels, last_result_programmes,
       created_at, updated_at
FROM epg_sources
WHERE id = $1
`, id)
	return scanEPGSourceRow(row)
}

func scanEPGSourceRow(row interface {
	Scan(dest ...any) error
}) (EPGSource, error) {
	var out EPGSource
	var lastRun sql.NullTime
	var lastSuccess sql.NullTime
	err := row.Scan(
		&out.ID,
		&out.Name,
		&out.SourceURL,
		&out.Enabled,
		&out.ScheduleTimes,
		&out.FetchTimeoutSec,
		&out.Status,
		&lastRun,
		&lastSuccess,
		&out.LastError,
		&out.LastResultChannels,
		&out.LastResultProgrammes,
		&out.CreatedAt,
		&out.UpdatedAt,
	)
	if err != nil {
		return EPGSource{}, err
	}
	if lastRun.Valid {
		t := lastRun.Time.UTC()
		out.LastRunAt = &t
	}
	if lastSuccess.Valid {
		t := lastSuccess.Time.UTC()
		out.LastSuccessAt = &t
	}
	return out, nil
}

func (r *Repository) CreateEPGSource(ctx context.Context, in EPGSource) (EPGSource, error) {
	var out EPGSource
	row := r.db.QueryRowContext(ctx, `
INSERT INTO epg_sources (name, source_url, enabled, schedule_times, fetch_timeout_sec, status, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, 'idle', NOW(), NOW())
RETURNING id, name, source_url, enabled, schedule_times, fetch_timeout_sec, status,
          last_run_at, last_success_at, last_error, last_result_channels, last_result_programmes,
          created_at, updated_at
`, strings.TrimSpace(in.Name), strings.TrimSpace(in.SourceURL), in.Enabled, strings.TrimSpace(in.ScheduleTimes), in.FetchTimeoutSec)
	scanned, err := scanEPGSourceRow(row)
	if err != nil {
		return out, err
	}
	return scanned, nil
}

func (r *Repository) UpdateEPGSource(ctx context.Context, in EPGSource) (EPGSource, error) {
	row := r.db.QueryRowContext(ctx, `
UPDATE epg_sources
SET name = $2,
    source_url = $3,
    enabled = $4,
    schedule_times = $5,
    fetch_timeout_sec = $6,
    updated_at = NOW()
WHERE id = $1
RETURNING id, name, source_url, enabled, schedule_times, fetch_timeout_sec, status,
          last_run_at, last_success_at, last_error, last_result_channels, last_result_programmes,
          created_at, updated_at
`, in.ID, strings.TrimSpace(in.Name), strings.TrimSpace(in.SourceURL), in.Enabled, strings.TrimSpace(in.ScheduleTimes), in.FetchTimeoutSec)
	return scanEPGSourceRow(row)
}

func (r *Repository) DeleteEPGSource(ctx context.Context, id int64) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM epg_sources WHERE id = $1`, id)
	return err
}

func (r *Repository) StartEPGImportRun(ctx context.Context, sourceID int64, triggerType string) (int64, error) {
	var runID int64
	if err := r.db.QueryRowContext(ctx, `
INSERT INTO epg_import_runs (source_id, trigger_type, status, message, started_at)
VALUES ($1, $2, 'running', '', NOW())
RETURNING id
`, sourceID, strings.TrimSpace(triggerType)).Scan(&runID); err != nil {
		return 0, err
	}
	_, _ = r.db.ExecContext(ctx, `
UPDATE epg_sources
SET status = 'running',
    last_error = '',
    updated_at = NOW()
WHERE id = $1
`, sourceID)
	return runID, nil
}

func (r *Repository) FinishEPGImportRun(ctx context.Context, runID int64, sourceID int64, status string, message string, channels int, programmes int) error {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "error"
	}
	if _, err := r.db.ExecContext(ctx, `
UPDATE epg_import_runs
SET status = $2,
    message = $3,
    channels_count = $4,
    programmes_count = $5,
    finished_at = NOW()
WHERE id = $1
`, runID, status, strings.TrimSpace(message), channels, programmes); err != nil {
		return err
	}
	success := status == "ok"
	if success {
		_, _ = r.db.ExecContext(ctx, `
UPDATE epg_sources
SET status = 'ok',
    last_run_at = NOW(),
    last_success_at = NOW(),
    last_error = '',
    last_result_channels = $2,
    last_result_programmes = $3,
    updated_at = NOW()
WHERE id = $1
`, sourceID, channels, programmes)
		return nil
	}
	_, _ = r.db.ExecContext(ctx, `
UPDATE epg_sources
SET status = 'error',
    last_run_at = NOW(),
    last_error = $2,
    last_result_channels = $3,
    last_result_programmes = $4,
    updated_at = NOW()
WHERE id = $1
`, sourceID, strings.TrimSpace(message), channels, programmes)
	return nil
}

func (r *Repository) ListEPGImportRuns(ctx context.Context, sourceID int64, limit int) ([]EPGImportRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := `
SELECT id, source_id, trigger_type, status, message, channels_count, programmes_count, started_at, finished_at
FROM epg_import_runs
`
	args := []any{}
	if sourceID > 0 {
		query += " WHERE source_id = $1"
		args = append(args, sourceID)
	}
	query += fmt.Sprintf(" ORDER BY started_at DESC LIMIT %d", limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EPGImportRun, 0)
	for rows.Next() {
		var item EPGImportRun
		var finished sql.NullTime
		if err := rows.Scan(
			&item.ID,
			&item.SourceID,
			&item.TriggerType,
			&item.Status,
			&item.Message,
			&item.ChannelsCount,
			&item.ProgrammesCount,
			&item.StartedAt,
			&finished,
		); err != nil {
			return nil, err
		}
		if finished.Valid {
			t := finished.Time.UTC()
			item.FinishedAt = &t
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) ReplaceEPGSourceData(ctx context.Context, sourceID int64, channels []EPGChannel, programmes []EPGProgrammeInput) (int, int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM epg_programmes WHERE source_id = $1`, sourceID); err != nil {
		return 0, 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM epg_channels WHERE source_id = $1`, sourceID); err != nil {
		return 0, 0, err
	}

	channelIDByTVG := make(map[string]int64, len(channels))
	insertedChannels := 0
	for _, ch := range channels {
		tvgID := strings.TrimSpace(ch.TVGID)
		if tvgID == "" {
			continue
		}
		var channelID int64
		if err := tx.QueryRowContext(ctx, `
INSERT INTO epg_channels (source_id, tvg_id, display_name, normalized_name, icon_url, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
RETURNING id
`, sourceID, tvgID, strings.TrimSpace(ch.DisplayName), strings.TrimSpace(ch.NormalizedName), strings.TrimSpace(ch.IconURL)).Scan(&channelID); err != nil {
			return 0, 0, err
		}
		channelIDByTVG[tvgID] = channelID
		insertedChannels++
	}

	insertedProgrammes := 0
	for _, pr := range programmes {
		tvgID := strings.TrimSpace(pr.TVGID)
		channelID := channelIDByTVG[tvgID]
		if channelID <= 0 {
			continue
		}
		if pr.StopAt.Before(pr.StartAt) || pr.StopAt.Equal(pr.StartAt) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO epg_programmes (source_id, channel_id, tvg_id, title, description, category, start_at, stop_at, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
`, sourceID, channelID, tvgID, strings.TrimSpace(pr.Title), strings.TrimSpace(pr.Description), strings.TrimSpace(pr.Category), pr.StartAt.UTC(), pr.StopAt.UTC()); err != nil {
			return 0, 0, err
		}
		insertedProgrammes++
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return insertedChannels, insertedProgrammes, nil
}

func (r *Repository) ListEPGChannelsBySource(ctx context.Context, sourceID int64) ([]EPGChannel, error) {
	query := `
SELECT id, source_id, tvg_id, display_name, normalized_name, icon_url, created_at, updated_at
FROM epg_channels
`
	args := []any{}
	if sourceID > 0 {
		query += " WHERE source_id = $1"
		args = append(args, sourceID)
	}
	query += " ORDER BY tvg_id ASC, source_id ASC"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EPGChannel, 0)
	for rows.Next() {
		var ch EPGChannel
		if err := rows.Scan(&ch.ID, &ch.SourceID, &ch.TVGID, &ch.DisplayName, &ch.NormalizedName, &ch.IconURL, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (r *Repository) ListStreamsByBouquetForEPGMatch(ctx context.Context, bouquetID int64) ([]EPGMatchStreamItem, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, epg_id
FROM streams
WHERE bouquet_id = $1
ORDER BY id ASC
`, bouquetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EPGMatchStreamItem, 0)
	for rows.Next() {
		var item EPGMatchStreamItem
		if err := rows.Scan(&item.StreamID, &item.StreamName, &item.CurrentEPG); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) BulkUpdateStreamsEPGID(ctx context.Context, updates map[int64]string) (int, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	updated := 0
	for streamID, epgID := range updates {
		res, err := tx.ExecContext(ctx, `
UPDATE streams
SET epg_id = $2,
    updated_at = NOW()
WHERE id = $1
`, streamID, strings.TrimSpace(epgID))
		if err != nil {
			return 0, err
		}
		affected, _ := res.RowsAffected()
		if affected > 0 {
			updated++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

func (r *Repository) ListXMLTVChannelsByLine(ctx context.Context, lineID int64) ([]PlayableStream, error) {
	if lineID > 0 {
		return r.ListLinePlayableStreams(ctx, lineID)
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, bouquet_id, name, logo_url, epg_id, stream_type
FROM streams
WHERE status = 'active'
ORDER BY id ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PlayableStream, 0)
	for rows.Next() {
		var item PlayableStream
		if err := rows.Scan(&item.ID, &item.BouquetID, &item.Name, &item.LogoURL, &item.EPGID, &item.Type); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (r *Repository) ListProgrammesByTVGIDs(ctx context.Context, tvgIDs []string, from time.Time, to time.Time) ([]EPGProgramme, error) {
	if len(tvgIDs) == 0 {
		return []EPGProgramme{}, nil
	}
	query := `
SELECT id, tvg_id, title, description, category, start_at, stop_at
FROM epg_programmes
WHERE tvg_id = ANY($1::text[])
  AND stop_at > $2
  AND start_at < $3
ORDER BY tvg_id ASC, start_at ASC
`
	rows, err := r.db.QueryContext(ctx, query, stringArray(tvgIDs), from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EPGProgramme, 0)
	for rows.Next() {
		var item EPGProgramme
		if err := rows.Scan(&item.ID, &item.TVGID, &item.Title, &item.Description, &item.Category, &item.StartAt, &item.StopAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

type stringArray []string

func (a stringArray) Value() (driver.Value, error) {
	if len(a) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, v := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(v, `"`, `\"`))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String(), nil
}
