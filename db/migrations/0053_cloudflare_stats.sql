CREATE TABLE IF NOT EXISTS cf_zone_stats (
    zone_id BIGINT PRIMARY KEY REFERENCES cf_zones(id) ON DELETE CASCADE,
    captured_at TIMESTAMPTZ NULL,
    requests BIGINT NOT NULL DEFAULT 0,
    bytes BIGINT NOT NULL DEFAULT 0,
    threats BIGINT NOT NULL DEFAULT 0,
    cached_requests BIGINT NOT NULL DEFAULT 0,
    uniques BIGINT NOT NULL DEFAULT 0,
    firewall_events BIGINT NOT NULL DEFAULT 0,
    window_label TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
