CREATE TABLE IF NOT EXISTS line_super_bouquets (
    line_id BIGINT PRIMARY KEY REFERENCES lines(id) ON DELETE CASCADE,
    movies_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    shows_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO line_super_bouquets (line_id, movies_enabled, shows_enabled, created_at, updated_at)
SELECT l.id, TRUE, TRUE, NOW(), NOW()
FROM lines l
ON CONFLICT (line_id) DO NOTHING;

INSERT INTO line_bouquets (line_id, bouquet_id)
SELECT lsb.line_id, b.id
FROM line_super_bouquets lsb
JOIN bouquets b
  ON b.status = 'active'
 AND (
      (lsb.movies_enabled AND b.content_type = 'vod')
   OR (lsb.shows_enabled AND b.content_type = 'series')
 )
ON CONFLICT (line_id, bouquet_id) DO NOTHING;
