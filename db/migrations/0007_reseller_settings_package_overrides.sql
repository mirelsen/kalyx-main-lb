CREATE TABLE IF NOT EXISTS reseller_settings (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    email TEXT NOT NULL DEFAULT '',
    member_group TEXT NOT NULL DEFAULT '',
    reseller_dns TEXT NOT NULL DEFAULT '',
    verified BOOLEAN NOT NULL DEFAULT FALSE,
    credit_expiration_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    credit_expire_at TIMESTAMPTZ NULL,
    package_override_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    notes TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS reseller_package_overrides (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    package_code TEXT NOT NULL,
    package_name TEXT NOT NULL,
    default_credits NUMERIC(12,2) NOT NULL CHECK (default_credits > 0),
    override_credits NUMERIC(12,2) NULL CHECK (override_credits > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, package_code)
);

CREATE INDEX IF NOT EXISTS idx_reseller_package_overrides_user_id
    ON reseller_package_overrides(user_id);
