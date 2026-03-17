CREATE TABLE IF NOT EXISTS epg_settings (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    xmltv_shift_hours INTEGER NOT NULL DEFAULT 0 CHECK (xmltv_shift_hours BETWEEN -24 AND 24),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO epg_settings (id, xmltv_shift_hours, updated_at)
VALUES (1, 0, NOW())
ON CONFLICT (id) DO NOTHING;
