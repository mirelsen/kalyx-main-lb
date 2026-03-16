CREATE TABLE IF NOT EXISTS epg_sources (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    source_url TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    schedule_times TEXT NOT NULL DEFAULT '',
    fetch_timeout_sec INTEGER NOT NULL DEFAULT 30 CHECK (fetch_timeout_sec > 0),
    status TEXT NOT NULL DEFAULT 'idle',
    last_run_at TIMESTAMPTZ NULL,
    last_success_at TIMESTAMPTZ NULL,
    last_error TEXT NOT NULL DEFAULT '',
    last_result_channels INTEGER NOT NULL DEFAULT 0,
    last_result_programmes INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_epg_sources_url_unique
    ON epg_sources ((LOWER(TRIM(source_url))));

CREATE TABLE IF NOT EXISTS epg_import_runs (
    id BIGSERIAL PRIMARY KEY,
    source_id BIGINT NOT NULL REFERENCES epg_sources(id) ON DELETE CASCADE,
    trigger_type TEXT NOT NULL DEFAULT 'manual',
    status TEXT NOT NULL DEFAULT 'running',
    message TEXT NOT NULL DEFAULT '',
    channels_count INTEGER NOT NULL DEFAULT 0,
    programmes_count INTEGER NOT NULL DEFAULT 0,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_epg_import_runs_source_started
    ON epg_import_runs (source_id, started_at DESC);

CREATE TABLE IF NOT EXISTS epg_channels (
    id BIGSERIAL PRIMARY KEY,
    source_id BIGINT NOT NULL REFERENCES epg_sources(id) ON DELETE CASCADE,
    tvg_id TEXT NOT NULL,
    display_name TEXT NOT NULL DEFAULT '',
    normalized_name TEXT NOT NULL DEFAULT '',
    icon_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_epg_channels_source_tvg_unique
    ON epg_channels (source_id, tvg_id);

CREATE INDEX IF NOT EXISTS idx_epg_channels_source_norm
    ON epg_channels (source_id, normalized_name);

CREATE TABLE IF NOT EXISTS epg_programmes (
    id BIGSERIAL PRIMARY KEY,
    source_id BIGINT NOT NULL REFERENCES epg_sources(id) ON DELETE CASCADE,
    channel_id BIGINT NOT NULL REFERENCES epg_channels(id) ON DELETE CASCADE,
    tvg_id TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT '',
    start_at TIMESTAMPTZ NOT NULL,
    stop_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_epg_programmes_channel_start
    ON epg_programmes (channel_id, start_at);

CREATE INDEX IF NOT EXISTS idx_epg_programmes_tvg_start
    ON epg_programmes (tvg_id, start_at);
