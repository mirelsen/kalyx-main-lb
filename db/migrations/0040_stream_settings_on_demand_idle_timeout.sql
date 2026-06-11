ALTER TABLE stream_settings
    ADD COLUMN IF NOT EXISTS on_demand_idle_timeout_sec INTEGER NOT NULL DEFAULT 0;

ALTER TABLE stream_settings
    DROP CONSTRAINT IF EXISTS stream_settings_on_demand_idle_timeout_sec_nonnegative;

ALTER TABLE stream_settings
    ADD CONSTRAINT stream_settings_on_demand_idle_timeout_sec_nonnegative
    CHECK (on_demand_idle_timeout_sec >= 0);
