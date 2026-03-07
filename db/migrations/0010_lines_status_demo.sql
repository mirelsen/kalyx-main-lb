DO $$
DECLARE
    constraint_name text;
BEGIN
    FOR constraint_name IN
        SELECT con.conname
        FROM pg_constraint con
        WHERE con.conrelid = 'lines'::regclass
          AND con.contype = 'c'
          AND pg_get_constraintdef(con.oid) ILIKE '%status%'
    LOOP
        EXECUTE format('ALTER TABLE lines DROP CONSTRAINT %I', constraint_name);
    END LOOP;
END $$;

ALTER TABLE lines
    ADD CONSTRAINT lines_status_check CHECK (status IN ('ACTIVE', 'DEMO', 'SUSPENDED', 'EXPIRED'));
