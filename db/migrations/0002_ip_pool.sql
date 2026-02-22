CREATE TABLE IF NOT EXISTS ip_pool_entries (
    id BIGSERIAL PRIMARY KEY,
    label TEXT NOT NULL,
    ip INET NOT NULL,
    port INTEGER NOT NULL DEFAULT 80 CHECK (port > 0 AND port <= 65535),
    lb_node_id BIGINT NULL REFERENCES lb_nodes(id) ON DELETE SET NULL,
    weight INTEGER NOT NULL DEFAULT 1 CHECK (weight > 0),
    state TEXT NOT NULL CHECK (state IN ('ACTIVE', 'DRAIN', 'COOLDOWN', 'DISABLED')) DEFAULT 'ACTIVE',
    cooldown_until TIMESTAMPTZ NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_ip_pool_state ON ip_pool_entries(state);
