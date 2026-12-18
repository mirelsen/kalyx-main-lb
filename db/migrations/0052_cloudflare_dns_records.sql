CREATE TABLE IF NOT EXISTS cf_records (
    id BIGSERIAL PRIMARY KEY,
    zone_id BIGINT NOT NULL REFERENCES cf_zones(id) ON DELETE CASCADE,
    cf_record_id TEXT NOT NULL,
    record_type TEXT NOT NULL,
    name TEXT NOT NULL,
    content TEXT NOT NULL DEFAULT '',
    ttl INTEGER NOT NULL DEFAULT 1,
    proxied BOOLEAN,
    priority INTEGER,
    status TEXT NOT NULL DEFAULT 'present',
    last_synced_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (zone_id, cf_record_id)
);

CREATE INDEX IF NOT EXISTS idx_cf_records_zone ON cf_records (zone_id);
CREATE INDEX IF NOT EXISTS idx_cf_records_name ON cf_records (name);

CREATE TABLE IF NOT EXISTS cf_record_warnings (
    id BIGSERIAL PRIMARY KEY,
    zone_id BIGINT NOT NULL REFERENCES cf_zones(id) ON DELETE CASCADE,
    cf_record_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    before_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    after_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    links JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    dismissed_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_cf_record_warnings_zone ON cf_record_warnings (zone_id, dismissed_at);
