ALTER TABLE stream_settings
    ADD COLUMN IF NOT EXISTS scheduled_restart_days TEXT NULL;

