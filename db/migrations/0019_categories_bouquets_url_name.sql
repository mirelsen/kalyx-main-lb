DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_name = 'categories' AND column_name = 'slug'
    ) THEN
        EXECUTE 'ALTER TABLE categories RENAME COLUMN slug TO url_name';
    END IF;
END $$;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_name = 'bouquets' AND column_name = 'slug'
    ) THEN
        EXECUTE 'ALTER TABLE bouquets RENAME COLUMN slug TO url_name';
    END IF;
END $$;

DROP INDEX IF EXISTS idx_categories_type_slug;
CREATE UNIQUE INDEX IF NOT EXISTS idx_categories_type_url_name
    ON categories(type, url_name);

DROP INDEX IF EXISTS idx_bouquets_owner_slug;
CREATE UNIQUE INDEX IF NOT EXISTS idx_bouquets_owner_url_name
    ON bouquets(owner_type, COALESCE(owner_id, 0), url_name);
