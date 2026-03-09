CREATE TABLE IF NOT EXISTS streams (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    stream_type TEXT NOT NULL CHECK (stream_type IN ('live', 'radio', 'direct_source', 'ts_source')),
    bouquet_id BIGINT NOT NULL REFERENCES bouquets(id) ON DELETE RESTRICT,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    logo_url TEXT NOT NULL DEFAULT '',
    epg_id TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_streams_bouquet_status
    ON streams(bouquet_id, status, id);

CREATE TABLE IF NOT EXISTS stream_sources (
    id BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    source_url TEXT NOT NULL,
    priority INTEGER NOT NULL DEFAULT 1 CHECK (priority > 0),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    source_type TEXT NOT NULL CHECK (source_type IN ('http', 'https', 'udp', 'rtmp', 'rtp', 'ts')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_stream_sources_stream_priority
    ON stream_sources(stream_id, priority, id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_stream_sources_stream_priority_unique
    ON stream_sources(stream_id, priority);

CREATE TABLE IF NOT EXISTS stream_settings (
    id BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL UNIQUE REFERENCES streams(id) ON DELETE CASCADE,
    delivery_mode TEXT NOT NULL DEFAULT 'direct' CHECK (delivery_mode IN ('direct', 'hls', 'pts', 'ts')),
    on_demand BOOLEAN NOT NULL DEFAULT FALSE,
    use_cache BOOLEAN NOT NULL DEFAULT FALSE,
    restart_on_fail BOOLEAN NOT NULL DEFAULT TRUE,
    scheduled_restart_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    scheduled_restart_time TEXT NULL,
    probe_timeout_sec INTEGER NOT NULL DEFAULT 5 CHECK (probe_timeout_sec > 0),
    read_timeout_sec INTEGER NOT NULL DEFAULT 10 CHECK (read_timeout_sec > 0),
    user_agent TEXT NULL,
    http_referrer TEXT NULL,
    custom_headers_json JSONB NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS stream_nodes (
    id BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES lb_nodes(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('primary', 'backup')),
    is_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_stream_nodes_stream_node_unique
    ON stream_nodes(stream_id, node_id);

CREATE INDEX IF NOT EXISTS idx_stream_nodes_stream_role
    ON stream_nodes(stream_id, role, id);

CREATE TABLE IF NOT EXISTS stream_runtime (
    id BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES lb_nodes(id) ON DELETE CASCADE,
    current_source_id BIGINT NULL REFERENCES stream_sources(id) ON DELETE SET NULL,
    is_running BOOLEAN NOT NULL DEFAULT FALSE,
    last_start_at TIMESTAMPTZ NULL,
    last_stop_at TIMESTAMPTZ NULL,
    last_error TEXT NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ NULL,
    viewer_count INTEGER NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_stream_runtime_stream_node_unique
    ON stream_runtime(stream_id, node_id);

CREATE INDEX IF NOT EXISTS idx_stream_runtime_stream_updated
    ON stream_runtime(stream_id, updated_at DESC);
