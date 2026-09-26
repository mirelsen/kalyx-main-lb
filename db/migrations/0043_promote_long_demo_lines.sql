UPDATE lines
SET status = 'ACTIVE',
    updated_at = NOW()
WHERE status = 'DEMO'
  AND (
    expires_at IS NULL
    OR expires_at > NOW() + INTERVAL '24 hours'
  );
