CREATE TABLE IF NOT EXISTS security_rules (
    id BIGSERIAL PRIMARY KEY,
    rule_type TEXT NOT NULL,
    action TEXT NOT NULL,
    value TEXT NOT NULL DEFAULT '',
    scope TEXT NOT NULL DEFAULT 'global',
    threshold INTEGER NOT NULL DEFAULT 0,
    window_seconds INTEGER NOT NULL DEFAULT 0,
    ban_seconds INTEGER NOT NULL DEFAULT 0,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    position INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_security_rules_rule_type_enabled
    ON security_rules(rule_type, enabled, position, id);

CREATE TABLE IF NOT EXISTS security_bans (
    id BIGSERIAL PRIMARY KEY,
    ip TEXT NOT NULL,
    scope TEXT NOT NULL DEFAULT 'global',
    reason TEXT NOT NULL DEFAULT '',
    country TEXT NOT NULL DEFAULT '',
    asn BIGINT,
    isp TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    source_rule_id BIGINT,
    expires_at TIMESTAMPTZ NOT NULL,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lifted_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_security_bans_active_expires
    ON security_bans(active, expires_at DESC);

CREATE TABLE IF NOT EXISTS security_logs (
    id BIGSERIAL PRIMARY KEY,
    decision TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    ip TEXT NOT NULL DEFAULT '',
    country TEXT NOT NULL DEFAULT '',
    asn BIGINT,
    isp TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL DEFAULT '',
    rule_type TEXT NOT NULL DEFAULT '',
    rule_id BIGINT,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_security_logs_created
    ON security_logs(created_at DESC);
