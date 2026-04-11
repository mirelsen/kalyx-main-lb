-- Safe orphan CLIENT cleanup playbook (manual reference).
-- This mirrors the MAIN Settings -> Cleanup orphan workflow:
-- 1) dry-run report
-- 2) strict relink (exact 1-to-1 username match)
-- 3) delete remaining ACTIVE CLIENT orphans
--
-- Run against PostgreSQL database "kalyx".

-- Step 0: count orphan ACTIVE CLIENT users.
SELECT COUNT(*)::int AS orphan_clients_before
FROM users u
LEFT JOIN lines l ON l.client_user_id = u.id
WHERE u.role = 'CLIENT'
  AND u.status = 'ACTIVE'
  AND l.id IS NULL;

-- Step 1 (dry-run): relink candidates with strict 1-to-1 match.
WITH orphan_users AS (
    SELECT u.id, u.username
    FROM users u
    LEFT JOIN lines l ON l.client_user_id = u.id
    WHERE u.role = 'CLIENT'
      AND u.status = 'ACTIVE'
      AND l.id IS NULL
),
unique_orphans AS (
    SELECT MIN(id) AS user_id, username
    FROM orphan_users
    GROUP BY username
    HAVING COUNT(*) = 1
),
unique_lines AS (
    SELECT MIN(id) AS line_id, username
    FROM lines
    WHERE client_user_id IS NULL
    GROUP BY username
    HAVING COUNT(*) = 1
)
SELECT o.user_id, o.username, l.line_id
FROM unique_orphans o
JOIN unique_lines l ON l.username = o.username
ORDER BY o.user_id;

-- Step 2 (apply): run in a transaction.
-- BEGIN;
-- WITH orphan_users AS (
--     SELECT u.id, u.username
--     FROM users u
--     LEFT JOIN lines l ON l.client_user_id = u.id
--     WHERE u.role = 'CLIENT'
--       AND u.status = 'ACTIVE'
--       AND l.id IS NULL
-- ),
-- unique_orphans AS (
--     SELECT MIN(id) AS user_id, username
--     FROM orphan_users
--     GROUP BY username
--     HAVING COUNT(*) = 1
-- ),
-- unique_lines AS (
--     SELECT MIN(id) AS line_id, username
--     FROM lines
--     WHERE client_user_id IS NULL
--     GROUP BY username
--     HAVING COUNT(*) = 1
-- ),
-- relink AS (
--     UPDATE lines l
--     SET client_user_id = o.user_id,
--         updated_at = NOW()
--     FROM unique_orphans o
--     JOIN unique_lines ul ON ul.username = o.username
--     WHERE l.id = ul.line_id
--       AND l.client_user_id IS NULL
--     RETURNING l.id AS line_id, o.user_id, o.username
-- )
-- SELECT * FROM relink ORDER BY user_id;
--
-- DELETE FROM users u
-- USING (
--     SELECT u2.id
--     FROM users u2
--     LEFT JOIN lines l2 ON l2.client_user_id = u2.id
--     WHERE u2.role = 'CLIENT'
--       AND u2.status = 'ACTIVE'
--       AND l2.id IS NULL
-- ) d
-- WHERE u.id = d.id;
-- COMMIT;

-- Step 3: verify no orphan ACTIVE CLIENT users remain.
SELECT COUNT(*)::int AS orphan_clients_after
FROM users u
LEFT JOIN lines l ON l.client_user_id = u.id
WHERE u.role = 'CLIENT'
  AND u.status = 'ACTIVE'
  AND l.id IS NULL;
