UPDATE reseller_package_overrides
SET package_name = CASE package_code
    WHEN 'full_1m' THEN 'full'
    WHEN 'full_2m' THEN 'full 2 luni'
    WHEN 'full_3m' THEN 'full 3 luni'
    WHEN 'full_6m' THEN 'full 6 luni'
    WHEN 'full_1y' THEN 'full 1 an'
    ELSE package_name
END,
updated_at = NOW()
WHERE package_code IN ('full_1m', 'full_2m', 'full_3m', 'full_6m', 'full_1y');
