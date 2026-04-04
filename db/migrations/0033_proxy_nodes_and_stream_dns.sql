CREATE TABLE IF NOT EXISTS proxy_nodes (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    public_ip INET NULL,
    ssh_port INTEGER NOT NULL DEFAULT 22,
    status TEXT NOT NULL DEFAULT 'OFFLINE' CHECK (status IN ('ONLINE', 'OFFLINE', 'PROVISIONING', 'ERROR')),
    last_heartbeat_at TIMESTAMPTZ NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_proxy_nodes_status ON proxy_nodes(status);
CREATE INDEX IF NOT EXISTS idx_proxy_nodes_public_ip ON proxy_nodes(public_ip);

ALTER TABLE dns_entries
    ADD COLUMN IF NOT EXISTS proxy_node_id BIGINT NULL REFERENCES proxy_nodes(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_dns_entries_proxy_node_id ON dns_entries(proxy_node_id);

ALTER TABLE lines
    ADD COLUMN IF NOT EXISTS stream_dns_entry_id BIGINT NULL REFERENCES dns_entries(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_lines_stream_dns_entry_id ON lines(stream_dns_entry_id);
