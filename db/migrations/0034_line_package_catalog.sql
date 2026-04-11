CREATE TABLE IF NOT EXISTS line_package_catalog (
    package_code TEXT PRIMARY KEY,
    package_name TEXT NOT NULL,
    duration_hours INT NOT NULL DEFAULT 0 CHECK (duration_hours >= 0),
    max_connections INT NOT NULL DEFAULT 1 CHECK (max_connections > 0),
    connection_increment INT NOT NULL DEFAULT 0 CHECK (connection_increment >= 0),
    default_credits NUMERIC(12,2) NOT NULL CHECK (default_credits > 0),
    allow_create BOOLEAN NOT NULL DEFAULT TRUE,
    allow_extend BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order INT NOT NULL DEFAULT 1000,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO line_package_catalog (package_code, package_name, duration_hours, max_connections, connection_increment, default_credits, allow_create, allow_extend, sort_order)
VALUES
    ('full_24h', 'full', 24, 1, 0, 1.00, TRUE, TRUE, 10),
    ('full_1m', 'full 1 luna', 720, 1, 0, 1.00, TRUE, TRUE, 20),
    ('full_2m', 'full 2 luni', 1440, 1, 0, 2.00, TRUE, TRUE, 30),
    ('full_3m', 'full 3 luni', 2160, 1, 0, 3.00, TRUE, TRUE, 40),
    ('full_6m', 'full 6 luni', 4320, 1, 0, 5.00, TRUE, TRUE, 50),
    ('full_1y', 'full 1 an', 8640, 1, 0, 10.00, TRUE, TRUE, 60),
    ('full_1m_2conn', '1luna+2conex', 720, 2, 0, 1.50, TRUE, TRUE, 70),
    ('full_6m_2conn', '6luni+2conex', 4320, 2, 0, 6.00, TRUE, TRUE, 80),
    ('full_6m_3conn', '6luni+3conex', 4320, 3, 0, 7.00, TRUE, TRUE, 90),
    ('full_1y_2conn', '1an+2conex', 8640, 2, 0, 12.00, TRUE, TRUE, 100),
    ('add_1conn', '+ 1 conex', 0, 2, 1, 0.50, FALSE, TRUE, 110),
    ('add_2conn', '+2Conex(1 CREDIT)', 0, 3, 2, 1.00, FALSE, TRUE, 120),
    ('full_1y_3conn', '1 an -3conex/luni', 8640, 3, 0, 12.00, TRUE, TRUE, 130)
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
