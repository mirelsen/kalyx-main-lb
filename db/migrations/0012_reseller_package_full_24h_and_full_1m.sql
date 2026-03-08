INSERT INTO reseller_package_overrides (user_id, package_code, package_name, default_credits, override_credits, updated_at)
SELECT u.id, 'full_24h', 'full', 1.00, NULL, NOW()
FROM users u
WHERE UPPER(TRIM(u.role)) IN ('RESELLER', 'SUBRESELLER')
  AND NOT EXISTS (
    SELECT 1
    FROM reseller_package_overrides rpo
    WHERE rpo.user_id = u.id
      AND rpo.package_code = 'full_24h'
  );

INSERT INTO reseller_package_overrides (user_id, package_code, package_name, default_credits, override_credits, updated_at)
SELECT u.id, 'full_1m', 'full 1 luna', 1.00, NULL, NOW()
FROM users u
WHERE UPPER(TRIM(u.role)) IN ('RESELLER', 'SUBRESELLER')
  AND NOT EXISTS (
    SELECT 1
    FROM reseller_package_overrides rpo
    WHERE rpo.user_id = u.id
      AND rpo.package_code = 'full_1m'
  );

UPDATE reseller_package_overrides
SET package_name = CASE package_code
  WHEN 'full_24h' THEN 'full'
  WHEN 'full_1m' THEN 'full 1 luna'
  ELSE package_name
END,
updated_at = NOW()
WHERE package_code IN ('full_24h', 'full_1m');
