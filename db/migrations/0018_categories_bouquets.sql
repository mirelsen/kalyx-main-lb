CREATE TABLE IF NOT EXISTS categories (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    url_name TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('live', 'vod', 'series', 'radio')),
    parent_id BIGINT NULL REFERENCES categories(id) ON DELETE SET NULL,
    sort_order INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_categories_type_url_name
    ON categories(type, url_name);

CREATE INDEX IF NOT EXISTS idx_categories_parent_sort
    ON categories(parent_id, sort_order, id);

CREATE TABLE IF NOT EXISTS bouquets (
    id BIGSERIAL PRIMARY KEY,
    name TEXT NOT NULL,
    url_name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    owner_type TEXT NOT NULL DEFAULT 'system' CHECK (owner_type IN ('system', 'reseller')),
    owner_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_bouquets_owner_url_name
    ON bouquets(owner_type, COALESCE(owner_id, 0), url_name);

CREATE INDEX IF NOT EXISTS idx_bouquets_owner
    ON bouquets(owner_type, owner_id, status, id);

CREATE TABLE IF NOT EXISTS bouquet_categories (
    id BIGSERIAL PRIMARY KEY,
    bouquet_id BIGINT NOT NULL REFERENCES bouquets(id) ON DELETE CASCADE,
    category_id BIGINT NOT NULL REFERENCES categories(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_bouquet_categories_unique
    ON bouquet_categories(bouquet_id, category_id);

CREATE INDEX IF NOT EXISTS idx_bouquet_categories_bouquet
    ON bouquet_categories(bouquet_id, id);

CREATE TABLE IF NOT EXISTS bouquet_items (
    id BIGSERIAL PRIMARY KEY,
    bouquet_id BIGINT NOT NULL REFERENCES bouquets(id) ON DELETE CASCADE,
    content_type TEXT NOT NULL CHECK (content_type IN ('live', 'vod', 'series', 'radio')),
    content_id BIGINT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_bouquet_items_unique
    ON bouquet_items(bouquet_id, content_type, content_id);

CREATE INDEX IF NOT EXISTS idx_bouquet_items_bouquet
    ON bouquet_items(bouquet_id, id);

CREATE TABLE IF NOT EXISTS line_bouquets (
    id BIGSERIAL PRIMARY KEY,
    line_id BIGINT NOT NULL REFERENCES lines(id) ON DELETE CASCADE,
    bouquet_id BIGINT NOT NULL REFERENCES bouquets(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_line_bouquets_unique
    ON line_bouquets(line_id, bouquet_id);

CREATE INDEX IF NOT EXISTS idx_line_bouquets_line
    ON line_bouquets(line_id, id);
