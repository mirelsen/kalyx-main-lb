CREATE TABLE IF NOT EXISTS users (
    id BIGSERIAL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('ADMIN', 'RESELLER', 'SUBRESELLER')),
    owner_reseller_id BIGINT NULL,
    status TEXT NOT NULL DEFAULT 'ACTIVE',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_login_at TIMESTAMPTZ NULL
);

CREATE TABLE IF NOT EXISTS lines (
    id BIGSERIAL PRIMARY KEY,
    owner_reseller_id BIGINT NOT NULL,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    password_enc TEXT NOT NULL,
    enc_version INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL CHECK (status IN ('ACTIVE', 'SUSPENDED', 'EXPIRED')) DEFAULT 'ACTIVE',
    expires_at TIMESTAMPTZ NULL,
    max_connections INTEGER NOT NULL DEFAULT 1 CHECK (max_connections > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS playlist_keys (
    id BIGSERIAL PRIMARY KEY,
    line_id BIGINT NOT NULL UNIQUE REFERENCES lines(id) ON DELETE CASCADE,
    key_hash TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK (status IN ('ACTIVE', 'REVOKED')) DEFAULT 'ACTIVE',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at TIMESTAMPTZ NULL,
    last_seen_at TIMESTAMPTZ NULL,
    last_seen_ip INET NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    actor_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    action TEXT NOT NULL,
    target_type TEXT NULL,
    target_id TEXT NULL,
    ip INET NULL,
    user_agent TEXT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE IF NOT EXISTS lb_nodes (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    public_ip INET NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('ONLINE', 'OFFLINE')) DEFAULT 'OFFLINE',
    last_heartbeat_at TIMESTAMPTZ NULL,
    capacity_score INTEGER NOT NULL DEFAULT 0,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);

CREATE TABLE IF NOT EXISTS dns_entries (
    id BIGSERIAL PRIMARY KEY,
    hostname TEXT NOT NULL,
    lb_node_id BIGINT NOT NULL REFERENCES lb_nodes(id) ON DELETE CASCADE,
    weight INTEGER NOT NULL DEFAULT 1 CHECK (weight > 0),
    state TEXT NOT NULL CHECK (state IN ('ACTIVE', 'DRAIN', 'COOLDOWN', 'DISABLED')) DEFAULT 'ACTIVE',
    cooldown_until TIMESTAMPTZ NULL,
    last_ok_at TIMESTAMPTZ NULL,
    fail_count INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_lines_owner ON lines(owner_reseller_id);
CREATE INDEX IF NOT EXISTS idx_lines_status ON lines(status);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor_user_id);
CREATE INDEX IF NOT EXISTS idx_dns_entries_state ON dns_entries(state);
