ALTER TABLE line_package_catalog
    DROP CONSTRAINT IF EXISTS line_package_catalog_default_credits_check;

ALTER TABLE line_package_catalog
    ADD CONSTRAINT line_package_catalog_default_credits_check CHECK (default_credits >= 0);

ALTER TABLE reseller_package_overrides
    DROP CONSTRAINT IF EXISTS reseller_package_overrides_default_credits_check;

ALTER TABLE reseller_package_overrides
    ADD CONSTRAINT reseller_package_overrides_default_credits_check CHECK (default_credits >= 0);

UPDATE line_package_catalog
SET default_credits = 0,
    updated_at = NOW()
WHERE package_code = 'demo_24h';

UPDATE reseller_package_overrides
SET default_credits = 0,
    updated_at = NOW()
WHERE package_code = 'demo_24h';
