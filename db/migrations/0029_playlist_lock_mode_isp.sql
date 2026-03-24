ALTER TABLE lines
    DROP CONSTRAINT IF EXISTS lines_playlist_lock_mode_check;

ALTER TABLE lines
    ADD CONSTRAINT lines_playlist_lock_mode_check
    CHECK (playlist_lock_mode IN ('off', 'soft', 'strict', 'isp'));
