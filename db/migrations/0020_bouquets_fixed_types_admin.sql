ALTER TABLE bouquets
    ADD COLUMN IF NOT EXISTS content_type TEXT NOT NULL DEFAULT 'live';

UPDATE bouquets
SET content_type = 'live'
WHERE content_type IS NULL OR TRIM(content_type) = '';

ALTER TABLE bouquets
    DROP CONSTRAINT IF EXISTS bouquets_content_type_check;

ALTER TABLE bouquets
    ADD CONSTRAINT bouquets_content_type_check
    CHECK (content_type IN ('live', 'vod', 'series', 'radio'));

DROP INDEX IF EXISTS idx_bouquets_owner_slug;
DROP INDEX IF EXISTS idx_bouquets_owner_url_name;

CREATE UNIQUE INDEX IF NOT EXISTS idx_bouquets_type_url_name
    ON bouquets(content_type, url_name);

ALTER TABLE bouquets
    DROP COLUMN IF EXISTS owner_type,
    DROP COLUMN IF EXISTS owner_id;

DROP TABLE IF EXISTS bouquet_categories;
DROP TABLE IF EXISTS categories;
