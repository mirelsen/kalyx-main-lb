-- Rollback A, before Telegram 2FA is activated: global_enabled stays false.
-- The pre-2FA API can run again and ignores these tables. Do not drop them.
-- Rollback B, after global_enabled is true: do not return to the pre-2FA API.
-- That API would accept password-only sessions. Keep a 2FA build and leave the policy on.
CREATE TABLE IF NOT EXISTS panel_telegram_policy (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    global_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    reseller_policy TEXT NOT NULL DEFAULT 'OFF' CHECK (reseller_policy IN ('OFF', 'OPTIONAL', 'REQUIRED')),
    subreseller_policy TEXT NOT NULL DEFAULT 'OFF' CHECK (subreseller_policy IN ('OFF', 'OPTIONAL', 'REQUIRED')),
    policy_epoch_global BIGINT NOT NULL DEFAULT 0,
    policy_epoch_reseller BIGINT NOT NULL DEFAULT 0,
    policy_epoch_subreseller BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO panel_telegram_policy (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS panel_telegram_bot (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    token_ciphertext TEXT NOT NULL DEFAULT '',
    bot_username TEXT NOT NULL DEFAULT '',
    webhook_secret_ciphertext TEXT NOT NULL DEFAULT '',
    previous_webhook_secret_ciphertext TEXT NOT NULL DEFAULT '',
    previous_webhook_secret_until TIMESTAMPTZ NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO panel_telegram_bot (id) VALUES (1) ON CONFLICT (id) DO NOTHING;

ALTER TABLE users ADD COLUMN IF NOT EXISTS telegram_user_id BIGINT NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS telegram_bound_at TIMESTAMPTZ NULL;
ALTER TABLE users ADD COLUMN IF NOT EXISTS telegram_generation BIGINT NOT NULL DEFAULT 0;

CREATE UNIQUE INDEX IF NOT EXISTS users_telegram_user_id_key
    ON users (telegram_user_id)
    WHERE telegram_user_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS panel_recovery_codes (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL UNIQUE,
    used_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS panel_recovery_codes_unused_idx
    ON panel_recovery_codes (user_id)
    WHERE used_at IS NULL;
