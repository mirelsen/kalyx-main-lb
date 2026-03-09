ALTER TABLE lines
    ADD COLUMN IF NOT EXISTS playlist_lock_mode TEXT NOT NULL DEFAULT 'off',
    ADD COLUMN IF NOT EXISTS last_ip INET NULL;

UPDATE lines
SET playlist_lock_mode = 'off'
WHERE playlist_lock_mode IS NULL OR TRIM(playlist_lock_mode) = '';

ALTER TABLE lines
    DROP CONSTRAINT IF EXISTS lines_playlist_lock_mode_check;

ALTER TABLE lines
    ADD CONSTRAINT lines_playlist_lock_mode_check
    CHECK (playlist_lock_mode IN ('off', 'soft', 'strict'));

ALTER TABLE playlist_keys
    ADD COLUMN IF NOT EXISTS key_enc TEXT NULL;
