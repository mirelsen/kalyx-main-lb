ALTER TABLE stream_settings
ADD COLUMN IF NOT EXISTS ffmpeg_profile_id TEXT NOT NULL DEFAULT '';
