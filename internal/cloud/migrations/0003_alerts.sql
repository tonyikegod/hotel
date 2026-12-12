-- Telegram alerts for the owner.
ALTER TABLE tenants ADD COLUMN telegram_chat_id TEXT NOT NULL DEFAULT '';
-- Local date of the last morning summary sent, so restarts never send twice.
ALTER TABLE tenants ADD COLUMN last_summary TEXT NOT NULL DEFAULT '';
