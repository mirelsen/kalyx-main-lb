ALTER TABLE users
    ADD COLUMN IF NOT EXISTS owner_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS owner_username_cache TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_ip INET NULL;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conname = 'users_role_check'
    ) THEN
        ALTER TABLE users DROP CONSTRAINT users_role_check;
    END IF;
END $$;

ALTER TABLE users
    ADD CONSTRAINT users_role_check CHECK (role IN ('ADMIN', 'RESELLER', 'SUBRESELLER', 'CLIENT'));

ALTER TABLE lines
    ADD COLUMN IF NOT EXISTS client_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS first_ip INET NULL,
    ADD COLUMN IF NOT EXISTS first_country TEXT NULL,
    ADD COLUMN IF NOT EXISTS first_asn BIGINT NULL,
    ADD COLUMN IF NOT EXISTS allowed_asn JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS last_channel TEXT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_lines_client_user_unique
    ON lines(client_user_id)
    WHERE client_user_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS user_credits (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    balance NUMERIC(14,2) NOT NULL DEFAULT 0 CHECK (balance >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS line_pricing (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    price NUMERIC(12,2) NOT NULL CHECK (price > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS credit_ledger (
    id BIGSERIAL PRIMARY KEY,
    actor_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    from_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    to_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    amount NUMERIC(14,2) NOT NULL CHECK (amount > 0),
    action TEXT NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_credit_ledger_from_user ON credit_ledger(from_user_id);
CREATE INDEX IF NOT EXISTS idx_credit_ledger_to_user ON credit_ledger(to_user_id);
CREATE INDEX IF NOT EXISTS idx_credit_ledger_created_at ON credit_ledger(created_at DESC);
