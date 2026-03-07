ALTER TABLE dns_entries
    ALTER COLUMN lb_node_id DROP NOT NULL;

CREATE TABLE IF NOT EXISTS dns_rotate_settings (
    node_scope TEXT PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    interval_minutes INTEGER NOT NULL DEFAULT 0 CHECK (interval_minutes >= 0),
    last_rotated_at TIMESTAMPTZ NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
