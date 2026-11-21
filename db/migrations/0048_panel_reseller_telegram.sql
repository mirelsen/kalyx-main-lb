-- Each reseller and subreseller can be tied to one Telegram account.
-- The switch stays off until an admin enables that account.
ALTER TABLE users ADD COLUMN IF NOT EXISTS telegram_otp_enabled BOOLEAN NOT NULL DEFAULT FALSE;
