-- Owner alerts wait here, not in memory (T221), so a restart of the VPS or
-- Telegram being down for hours loses none. dedupe names what a message is
-- about, so the same thing is only ever queued once.
CREATE TABLE alert_outbox (
  id         INTEGER PRIMARY KEY,
  tenant_id  INTEGER NOT NULL DEFAULT 0,        -- 0: the platform itself
  chat       TEXT    NOT NULL,
  dedupe     TEXT    NOT NULL UNIQUE,
  text       TEXT    NOT NULL,                  -- emptied once it is sent or given up
  silent     INTEGER NOT NULL DEFAULT 0,
  status     TEXT    NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','sent','failed','expired')),
  attempts   INTEGER NOT NULL DEFAULT 0,
  next_at    TEXT    NOT NULL,
  expires_at TEXT    NOT NULL,                  -- too late to be of use
  last_error TEXT    NOT NULL DEFAULT '',       -- a category, never the provider's words
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX alert_outbox_chat ON alert_outbox (chat, id) WHERE status = 'waiting';
CREATE INDEX alert_outbox_done ON alert_outbox (updated_at) WHERE status != 'waiting';

-- Hotels whose owner was told that the hotel's system is offline, so they are
-- told once, and told when it is back, even if the VPS restarted in between.
CREATE TABLE hotel_outages (
  tenant_id INTEGER PRIMARY KEY,
  since     TEXT NOT NULL,
  told_at   TEXT NOT NULL
);
