UPDATE reseller_package_overrides cur
SET package_code = 'full_24h',
    package_name = 'full',
    updated_at = NOW()
WHERE cur.package_code = 'full_1m'
  AND NOT EXISTS (
    SELECT 1
    FROM reseller_package_overrides other
    WHERE other.user_id = cur.user_id
      AND other.package_code = 'full_24h'
  );

DELETE FROM reseller_package_overrides cur
WHERE cur.package_code = 'full_1m'
  AND EXISTS (
    SELECT 1
    FROM reseller_package_overrides other
    WHERE other.user_id = cur.user_id
      AND other.package_code = 'full_24h'
  );
