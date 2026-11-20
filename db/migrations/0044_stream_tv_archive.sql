ALTER TABLE stream_settings
    ADD COLUMN IF NOT EXISTS archive_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS archive_hours INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS archive_node_id BIGINT NULL REFERENCES lb_nodes(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_stream_settings_archive_node
    ON stream_settings (archive_node_id)
    WHERE archive_enabled = TRUE;
