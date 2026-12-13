-- Numbered invoices. An invoice is a snapshot of the bill when it was made
-- (rule 8): later changes to the bill need a new invoice. Numbers run per
-- hotel per year without gaps and are never reused, even when voided.
CREATE TABLE invoices (
  id           INTEGER PRIMARY KEY,
  number       TEXT    NOT NULL UNIQUE,            -- INV-2026-00001
  year         INTEGER NOT NULL,
  seq          INTEGER NOT NULL,
  booking_id   INTEGER NOT NULL REFERENCES bookings(id),
  bill_to      TEXT    NOT NULL DEFAULT '',        -- company and address, or empty for the guest
  snapshot     TEXT    NOT NULL,                   -- JSON: hotel details and the bill as it was
  total_kobo   INTEGER NOT NULL,                   -- all charges incl. taxes
  balance_kobo INTEGER NOT NULL,                   -- still owed when issued
  status       TEXT    NOT NULL CHECK (status IN ('unpaid','paid','void')),
  paid_at      TEXT    NOT NULL DEFAULT '',
  void_reason  TEXT    NOT NULL DEFAULT '',
  staff_name   TEXT    NOT NULL DEFAULT '',
  created_at   TEXT    NOT NULL,
  updated_at   TEXT    NOT NULL,
  UNIQUE (year, seq)
);
CREATE INDEX invoices_booking ON invoices (booking_id);
CREATE INDEX invoices_created ON invoices (created_at);
