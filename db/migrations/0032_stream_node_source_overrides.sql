CREATE TABLE IF NOT EXISTS stream_node_source_overrides (
    id BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    node_id BIGINT NOT NULL REFERENCES lb_nodes(id) ON DELETE CASCADE,
    source_url TEXT NOT NULL,
    source_type TEXT NOT NULL CHECK (source_type IN ('http', 'https', 'udp', 'rtmp', 'rtp', 'ts')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (stream_id, node_id)
);

CREATE INDEX IF NOT EXISTS idx_stream_node_source_overrides_node_stream
    ON stream_node_source_overrides(node_id, stream_id);
