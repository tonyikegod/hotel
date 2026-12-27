-- One private chat per hotel. Manually configured alert recipients have
-- no report access. Rotating the bot or an owner's credentials breaks the link.
CREATE TABLE telegram_pairings (
  chat TEXT PRIMARY KEY,
  code_hash TEXT NOT NULL UNIQUE,
  expires_at TEXT NOT NULL
);
CREATE TABLE telegram_reports (
  tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
  owner_id INTEGER NOT NULL REFERENCES owners(id) ON DELETE CASCADE,
  owner_version INTEGER NOT NULL,
  bot_key TEXT NOT NULL,
  chat TEXT NOT NULL,
  daily INTEGER NOT NULL DEFAULT 0,
  weekly INTEGER NOT NULL DEFAULT 0,
  last_daily TEXT NOT NULL DEFAULT '',
  last_weekly TEXT NOT NULL DEFAULT '',
  linked_at TEXT NOT NULL
);
CREATE INDEX telegram_reports_chat ON telegram_reports(chat);
ALTER TABLE signup_checks ADD COLUMN telegram INTEGER NOT NULL DEFAULT 0;
ALTER TABLE signups ADD COLUMN via_telegram INTEGER NOT NULL DEFAULT 0;
