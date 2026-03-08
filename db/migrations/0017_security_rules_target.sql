ALTER TABLE security_rules
    ADD COLUMN IF NOT EXISTS target TEXT NOT NULL DEFAULT 'both';

UPDATE security_rules
SET target = 'both'
WHERE target IS NULL OR target = '';

