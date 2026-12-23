-- Guests waiting for a room (T126): when dates are sold out, a guest can ask
-- the platform's Telegram bot to tell them when a room is free. chat_id is
-- the guest's Telegram chat with the bot; told_at is when they were told.
CREATE TABLE room_waits (
  id           INTEGER PRIMARY KEY,
  tenant_id    INTEGER NOT NULL REFERENCES tenants(id),
  room_type_id INTEGER NOT NULL DEFAULT 0, -- 0: any room
  check_in     TEXT    NOT NULL,           -- YYYY-MM-DD
  check_out    TEXT    NOT NULL,
  chat_id      TEXT    NOT NULL,
  created_at   TEXT    NOT NULL,
  told_at      TEXT    NOT NULL DEFAULT '',
  UNIQUE (tenant_id, room_type_id, check_in, check_out, chat_id)
);
CREATE INDEX room_waits_open ON room_waits (told_at, tenant_id);
CREATE INDEX room_waits_chat ON room_waits (chat_id);
