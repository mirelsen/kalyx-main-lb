UPDATE reseller_package_overrides
SET
    package_name = CASE package_code
        WHEN 'full_1m' THEN 'ful'
        WHEN 'full_2m' THEN 'ful 2 luni'
        WHEN 'full_3m' THEN 'ful 3 luni'
        WHEN 'full_6m' THEN 'ful 6 luni'
        WHEN 'full_1y' THEN 'ful 1 an'
        WHEN 'full_1m_2conn' THEN '1luna+2conex'
        WHEN 'full_6m_2conn' THEN '6luni+2conex'
        WHEN 'full_6m_3conn' THEN '6luni+3conex'
        WHEN 'full_1y_2conn' THEN '1an+2conex'
        WHEN 'add_1conn' THEN '+ 1 conex'
        WHEN 'add_2conn' THEN '+2Conex(1 CREDIT)'
        WHEN 'full_1y_3conn' THEN '1 an -3conex/luni'
        ELSE package_name
    END,
    default_credits = CASE package_code
        WHEN 'full_1m' THEN 1.00
        WHEN 'full_2m' THEN 2.00
        WHEN 'full_3m' THEN 3.00
        WHEN 'full_6m' THEN 5.00
        WHEN 'full_1y' THEN 10.00
        WHEN 'full_1m_2conn' THEN 1.50
        WHEN 'full_6m_2conn' THEN 6.00
        WHEN 'full_6m_3conn' THEN 7.00
        WHEN 'full_1y_2conn' THEN 12.00
        WHEN 'add_1conn' THEN 0.50
        WHEN 'add_2conn' THEN 1.00
        WHEN 'full_1y_3conn' THEN 12.00
        ELSE default_credits
    END,
    updated_at = NOW()
WHERE package_code IN (
    'full_1m',
    'full_2m',
    'full_3m',
    'full_6m',
    'full_1y',
    'full_1m_2conn',
    'full_6m_2conn',
    'full_6m_3conn',
    'full_1y_2conn',
    'add_1conn',
    'add_2conn',
    'full_1y_3conn'
);
