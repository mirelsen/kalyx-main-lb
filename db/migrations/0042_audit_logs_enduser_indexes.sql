CREATE INDEX IF NOT EXISTS idx_audit_logs_enduser_id
    ON audit_logs (id DESC)
    WHERE action LIKE 'ENDUSER_%';

CREATE INDEX IF NOT EXISTS idx_audit_logs_enduser_target
    ON audit_logs (target_id, id DESC)
    WHERE action LIKE 'ENDUSER_%';
