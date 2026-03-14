ALTER TABLE stream_runtime
    ADD COLUMN IF NOT EXISTS runtime_status TEXT NOT NULL DEFAULT 'offline',
    ADD COLUMN IF NOT EXISTS last_ok_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS last_output_at TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS restart_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS source_fail_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_switch_at TIMESTAMPTZ NULL;

UPDATE stream_runtime
SET runtime_status = CASE WHEN is_running THEN 'running' ELSE 'offline' END
WHERE COALESCE(TRIM(runtime_status), '') = '';
