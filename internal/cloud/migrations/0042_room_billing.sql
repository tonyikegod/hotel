-- Room billing (T185). Every new setting starts switched off, so nothing any
-- hotel pays changes until the platform admin saves new prices. Bills already
-- issued are not touched.

-- Rooms after the first extra_after cost extra_room_kobo each (0: one price).
ALTER TABLE billing_settings ADD COLUMN extra_after INTEGER NOT NULL DEFAULT 0 CHECK (extra_after >= 0);
ALTER TABLE billing_settings ADD COLUMN extra_room_kobo INTEGER NOT NULL DEFAULT 0 CHECK (extra_room_kobo >= 0);
-- A whole year costs this many months (0: no yearly offer).
ALTER TABLE billing_settings ADD COLUMN year_months INTEGER NOT NULL DEFAULT 0 CHECK (year_months BETWEEN 0 AND 12);
-- The first founding_hotels new hotels get founding_days free instead of
-- trial_days. Counted from when the offer is switched on.
ALTER TABLE billing_settings ADD COLUMN founding_hotels INTEGER NOT NULL DEFAULT 0 CHECK (founding_hotels >= 0);
ALTER TABLE billing_settings ADD COLUMN founding_days INTEGER NOT NULL DEFAULT 0 CHECK (founding_days >= 0);
-- 1: a bill is for the most rooms switched on at once in the last 31 days,
-- not for those on at the moment the bill is made.
ALTER TABLE billing_settings ADD COLUMN count_highest INTEGER NOT NULL DEFAULT 0;

ALTER TABLE subscriptions ADD COLUMN founding INTEGER NOT NULL DEFAULT 0;
-- The owner's choice for the automatic card payment: a year at a time.
ALTER TABLE subscriptions ADD COLUMN yearly INTEGER NOT NULL DEFAULT 0;
-- A price agreed with this hotel alone, until own_until ('' = no end).
ALTER TABLE subscriptions ADD COLUMN own_price_kobo INTEGER CHECK (own_price_kobo >= 0);
ALTER TABLE subscriptions ADD COLUMN own_minimum_kobo INTEGER CHECK (own_minimum_kobo >= 0);
ALTER TABLE subscriptions ADD COLUMN own_until TEXT NOT NULL DEFAULT '';

-- How a bill was worked out, fixed when it is issued. amount_kobo is one
-- month until the owner pays for a year, which sets amount_kobo, months and
-- period_end as the payment is recorded.
ALTER TABLE billing_invoices ADD COLUMN extra_rooms INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_invoices ADD COLUMN extra_room_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_invoices ADD COLUMN rooms_day TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_invoices ADD COLUMN year_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_invoices ADD COLUMN months INTEGER NOT NULL DEFAULT 1;

-- What each payment was asked for (0: from before this change, the bill's amount).
ALTER TABLE billing_attempts ADD COLUMN amount_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_attempts ADD COLUMN months INTEGER NOT NULL DEFAULT 1;
CREATE INDEX billing_attempts_pending ON billing_attempts (created_at) WHERE status = 'pending';

-- The most rooms each hotel had switched on at once, each day.
CREATE TABLE room_counts (
  tenant_id INTEGER NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  day       TEXT    NOT NULL,
  rooms     INTEGER NOT NULL,
  PRIMARY KEY (tenant_id, day)
) WITHOUT ROWID;
