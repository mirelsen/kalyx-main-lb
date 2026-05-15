ALTER TABLE streams
    ADD COLUMN IF NOT EXISTS list_order INTEGER NOT NULL DEFAULT 0;

WITH ranked AS (
    SELECT id, ROW_NUMBER() OVER (ORDER BY id DESC) AS rn
    FROM streams
)
UPDATE streams s
SET list_order = ranked.rn
FROM ranked
WHERE s.id = ranked.id
  AND COALESCE(s.list_order, 0) = 0;

CREATE INDEX IF NOT EXISTS idx_streams_list_order
    ON streams(list_order, id);
