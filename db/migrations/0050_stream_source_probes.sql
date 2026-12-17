CREATE TABLE IF NOT EXISTS stream_source_probes (
    source_id BIGINT PRIMARY KEY REFERENCES stream_sources(id) ON DELETE CASCADE,
    stream_id BIGINT NOT NULL,
    status TEXT NOT NULL,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    error_text TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_stream_source_probes_stream
    ON stream_source_probes(stream_id);
