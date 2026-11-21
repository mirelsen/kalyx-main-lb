-- Admin login codes go to one approved Telegram ID, chosen on the login form.
-- Existing reseller bindings and the global policy are left unchanged.
CREATE TABLE IF NOT EXISTS panel_admin_telegram (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    telegram_user_id BIGINT NOT NULL CHECK (telegram_user_id > 0),
    label TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS panel_admin_telegram_chat_key
    ON panel_admin_telegram (telegram_user_id);

CREATE INDEX IF NOT EXISTS panel_admin_telegram_user_idx
    ON panel_admin_telegram (user_id);

INSERT INTO panel_admin_telegram (user_id, telegram_user_id)
SELECT id, telegram_user_id
FROM users
WHERE UPPER(TRIM(role)) = 'ADMIN' AND telegram_user_id IS NOT NULL
ON CONFLICT (telegram_user_id) DO NOTHING;
