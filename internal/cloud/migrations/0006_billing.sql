-- Hotel subscriptions: platform billing (T04).
--
-- Owner's decisions: a price per active room (with an optional monthly
-- minimum), set by the platform admin; a 30-day free trial; 3 days of grace
-- after a bill falls due. Owners pay by a Paystack link each month, or have
-- a saved card charged automatically. A price change applies from each
-- hotel's next bill: bills keep the amount they were issued with.

CREATE TABLE billing_settings (
  id                  INTEGER PRIMARY KEY CHECK (id = 1),
  price_per_room_kobo INTEGER NOT NULL DEFAULT 0 CHECK (price_per_room_kobo >= 0),
  minimum_kobo        INTEGER NOT NULL DEFAULT 0 CHECK (minimum_kobo >= 0),
  trial_days          INTEGER NOT NULL DEFAULT 30 CHECK (trial_days >= 0),
  grace_days          INTEGER NOT NULL DEFAULT 3 CHECK (grace_days >= 0),
  updated_at          TEXT    NOT NULL DEFAULT ''
);
INSERT INTO billing_settings (id) VALUES (1);

-- trial, active, past_due or suspended. Kept on the tenant row so the public
-- page can check it without another query (see bookingOpen).
ALTER TABLE tenants ADD COLUMN billing_state TEXT NOT NULL DEFAULT 'trial';

CREATE TABLE subscriptions (
  tenant_id   INTEGER PRIMARY KEY REFERENCES tenants(id),
  -- The first day (YYYY-MM-DD, Lagos) that is not paid for: the end of the
  -- trial, then the end of each paid month.
  due_date    TEXT    NOT NULL,
  -- Day of the month bills fall due (clamped to short months).
  anchor_day  INTEGER NOT NULL CHECK (anchor_day BETWEEN 1 AND 31),
  trial       INTEGER NOT NULL DEFAULT 1,
  auto_charge INTEGER NOT NULL DEFAULT 0,
  -- Paystack authorization_code of a saved card. A secret: never returned
  -- by any API, never logged.
  card_auth   TEXT    NOT NULL DEFAULT '',
  card_label  TEXT    NOT NULL DEFAULT '',
  card_email  TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL
);

-- Hotels that already exist get a full trial from today.
INSERT INTO subscriptions (tenant_id, due_date, anchor_day, updated_at)
  SELECT id, date('now', '+30 days'), CAST(strftime('%d', date('now', '+30 days')) AS INTEGER),
         strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
  FROM tenants;

-- One bill per hotel per period; the unique key makes issuing idempotent.
CREATE TABLE billing_invoices (
  id                  INTEGER PRIMARY KEY,
  tenant_id           INTEGER NOT NULL REFERENCES tenants(id),
  period_start        TEXT    NOT NULL,
  period_end          TEXT    NOT NULL,
  rooms               INTEGER NOT NULL,
  price_per_room_kobo INTEGER NOT NULL,
  amount_kobo         INTEGER NOT NULL CHECK (amount_kobo >= 0),
  status              TEXT    NOT NULL CHECK (status IN ('open', 'paid', 'void')),
  paid_at             TEXT    NOT NULL DEFAULT '',
  paid_by             TEXT    NOT NULL DEFAULT '', -- link, card, free
  paid_reference      TEXT    NOT NULL DEFAULT '',
  created_at          TEXT    NOT NULL,
  UNIQUE (tenant_id, period_start)
);
CREATE INDEX billing_invoices_open ON billing_invoices (status, tenant_id);

-- Every Paystack charge for a bill: a pay-now link or an automatic card
-- charge. A second successful payment for a bill that is already paid is
-- kept as refund_needed, never applied twice.
CREATE TABLE billing_attempts (
  reference  TEXT    PRIMARY KEY,
  invoice_id INTEGER NOT NULL REFERENCES billing_invoices(id),
  kind       TEXT    NOT NULL CHECK (kind IN ('link', 'card')),
  status     TEXT    NOT NULL CHECK (status IN ('pending', 'success', 'failed', 'refund_needed')),
  message    TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX billing_attempts_invoice ON billing_attempts (invoice_id);

-- Reminders already sent, one row per message and channel, so a message is
-- never sent twice however often the billing loop runs.
CREATE TABLE billing_notices (
  key     TEXT NOT NULL,
  channel TEXT NOT NULL,
  sent_at TEXT NOT NULL,
  PRIMARY KEY (key, channel)
);
