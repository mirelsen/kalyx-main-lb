-- One ADMIN row in the whole table, any status. Does not change existing rows.
-- Refuses to continue if more than one ADMIN is already present.
DO $$
DECLARE
    admin_count INTEGER;
BEGIN
    SELECT COUNT(*) INTO admin_count
    FROM users
    WHERE UPPER(TRIM(role)) = 'ADMIN';
    IF admin_count > 1 THEN
        RAISE EXCEPTION 'refusing panel session migration: % ADMIN users exist, expected at most one', admin_count;
    END IF;
END $$;

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS session_version BIGINT NOT NULL DEFAULT 1;

CREATE UNIQUE INDEX IF NOT EXISTS users_single_admin
    ON users ((true))
    WHERE UPPER(TRIM(role)) = 'ADMIN';
