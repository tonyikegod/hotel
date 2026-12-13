-- Cash shifts and the cashier close-out (T16). A cashier opens a shift with
-- the float in the drawer and closes it with the cash they counted. While
-- open, the money taken is worked out from bill payments and refunds
-- (folio_lines) and bar payments (order_payments) recorded by that person;
-- at close the totals are written here so the handover never changes.
-- Copied to the VPS so the owner sees every close-out.
CREATE TABLE shifts (
  id                    INTEGER PRIMARY KEY,
  staff_id              INTEGER NOT NULL,
  staff_name            TEXT    NOT NULL DEFAULT '',
  opened_at             TEXT    NOT NULL,
  float_kobo            INTEGER NOT NULL DEFAULT 0,
  closed_at             TEXT    NOT NULL DEFAULT '',
  closed_by             TEXT    NOT NULL DEFAULT '',
  -- What was taken during the shift, by method (in − out), frozen at close.
  cash_in_kobo          INTEGER NOT NULL DEFAULT 0,
  cash_out_kobo         INTEGER NOT NULL DEFAULT 0,
  pos_kobo              INTEGER NOT NULL DEFAULT 0,
  transfer_kobo         INTEGER NOT NULL DEFAULT 0,
  other_kobo            INTEGER NOT NULL DEFAULT 0,
  expected_cash_kobo    INTEGER NOT NULL DEFAULT 0,
  -- What the cashier counted. POS and transfer totals are optional (NULL).
  counted_cash_kobo     INTEGER NOT NULL DEFAULT 0,
  counted_pos_kobo      INTEGER,
  counted_transfer_kobo INTEGER,
  note                  TEXT    NOT NULL DEFAULT '',
  updated_at            TEXT    NOT NULL
);
-- One open shift per person; also checked inside the write.
CREATE UNIQUE INDEX shifts_one_open ON shifts (staff_id) WHERE closed_at = '';
CREATE INDEX shifts_opened ON shifts (opened_at);
