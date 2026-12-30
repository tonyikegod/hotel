-- A reminder that was being sent when the server stopped is sent again later,
-- instead of counting as sent (T185). Those already there were sent.
ALTER TABLE billing_notices ADD COLUMN done INTEGER NOT NULL DEFAULT 1;

-- Receipts and declined cards are written about once, at the moment they
-- happen, so the message is kept until it has gone out.
CREATE TABLE billing_messages (
  key        TEXT    PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  body       TEXT    NOT NULL, -- JSON
  created_at TEXT    NOT NULL
);
