ALTER TABLE lines
    DROP CONSTRAINT IF EXISTS lines_status_check;

ALTER TABLE lines
    ADD CONSTRAINT lines_status_check CHECK (status IN ('ACTIVE', 'DEMO', 'SUSPENDED', 'EXPIRED', 'BANNED'));
