ALTER TABLE bouquets
    ADD COLUMN IF NOT EXISTS list_order INTEGER NOT NULL DEFAULT 0;

UPDATE bouquets
SET list_order = id
WHERE COALESCE(list_order, 0) <= 0;

CREATE INDEX IF NOT EXISTS idx_bouquets_list_order
    ON bouquets(list_order, id);
