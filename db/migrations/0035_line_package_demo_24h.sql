INSERT INTO line_package_catalog (
    package_code,
    package_name,
    duration_hours,
    max_connections,
    connection_increment,
    default_credits,
    allow_create,
    allow_extend,
    sort_order,
    active,
    updated_at
)
VALUES (
    'demo_24h',
    'DEMO 24h',
    24,
    1,
    0,
    1.00,
    TRUE,
    FALSE,
    5,
    TRUE,
    NOW()
)
ON CONFLICT (package_code) DO UPDATE
SET
    package_name = EXCLUDED.package_name,
    duration_hours = EXCLUDED.duration_hours,
    max_connections = EXCLUDED.max_connections,
    connection_increment = EXCLUDED.connection_increment,
    default_credits = EXCLUDED.default_credits,
    allow_create = EXCLUDED.allow_create,
    allow_extend = EXCLUDED.allow_extend,
    sort_order = EXCLUDED.sort_order,
    active = TRUE,
    updated_at = NOW();
