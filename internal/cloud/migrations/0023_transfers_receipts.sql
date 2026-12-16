-- Bank transfers to the hotel's own account, receipts and a guest message
-- queue that survives a restart (T73).

-- The account guests pay into. One per hotel.
CREATE TABLE transfer_accounts (
  tenant_id      INTEGER PRIMARY KEY REFERENCES tenants(id),
  enabled        INTEGER NOT NULL DEFAULT 0,
  bank           TEXT    NOT NULL,
  account_number TEXT    NOT NULL,
  account_name   TEXT    NOT NULL,
  hours          INTEGER NOT NULL DEFAULT 2, -- how long a guest has to pay
  updated_at     TEXT    NOT NULL
);

-- How a payment was made. A 'transfer' payment never touches Paystack:
-- pending until the hotel says the money arrived, then paid and confirmed
-- like any other (0002_payments.sql).
ALTER TABLE payments ADD COLUMN method TEXT NOT NULL DEFAULT 'paystack';

CREATE TABLE transfers (
  payment_id     INTEGER PRIMARY KEY REFERENCES payments(id),
  token          TEXT    NOT NULL UNIQUE, -- the guest's private page
  phone          TEXT    NOT NULL,
  due_kobo       INTEGER NOT NULL,
  -- the account as the guest was shown it, whatever it changes to later
  bank           TEXT    NOT NULL,
  account_number TEXT    NOT NULL,
  account_name   TEXT    NOT NULL,
  pay_by         TEXT    NOT NULL,
  claimed_at     TEXT,                    -- the guest said "I have paid"
  reminded_at    TEXT,                    -- the owner was reminded to check
  closed_at      TEXT,
  closed_as      TEXT    NOT NULL DEFAULT '', -- expired | not_received | cancelled
  released       INTEGER NOT NULL DEFAULT 0   -- the hotel has freed the room
);
CREATE INDEX transfers_open ON transfers (closed_at, pay_by);

-- Private links to receipts: one per booking.
CREATE TABLE receipts (
  token       TEXT    PRIMARY KEY,
  tenant_id   INTEGER NOT NULL REFERENCES tenants(id),
  booking_ref TEXT    NOT NULL,
  created_at  TEXT    NOT NULL,
  UNIQUE (tenant_id, booking_ref)
);

-- Text a receipt link when staff take a payment at the desk. Off at first:
-- every SMS costs money.
ALTER TABLE tenants ADD COLUMN receipt_sms INTEGER NOT NULL DEFAULT 0;

-- SMS and email to guests, kept until sent. dedupe stops the same message
-- going out twice when a payment is reported twice.
CREATE TABLE guest_outbox (
  id          INTEGER PRIMARY KEY,
  tenant_id   INTEGER NOT NULL REFERENCES tenants(id),
  dedupe      TEXT    NOT NULL UNIQUE,
  purpose     TEXT    NOT NULL,
  booking_ref TEXT    NOT NULL DEFAULT '',
  payload     TEXT    NOT NULL, -- JSON; emptied once finished
  status      TEXT    NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'sent', 'failed')),
  attempts    INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT    NOT NULL DEFAULT '',
  next_at     TEXT    NOT NULL,
  created_at  TEXT    NOT NULL,
  updated_at  TEXT    NOT NULL
);
CREATE INDEX guest_outbox_due ON guest_outbox (status, next_at);
CREATE INDEX guest_outbox_booking ON guest_outbox (tenant_id, booking_ref);
