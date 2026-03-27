ALTER TABLE dns_entries
    ADD COLUMN IF NOT EXISTS owner_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_dns_entries_owner_user_id ON dns_entries(owner_user_id);
