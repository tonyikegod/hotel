-- The hotel's books (T132). The journal itself is not stored: it is worked
-- out from bills, bar orders, expenses and cash shifts, so it can never
-- disagree with them. These two tables hold what can't be worked out.

-- Names and numbers the hotel gave its accounts, to match its QuickBooks.
-- key says which account: "cash", "rooms:3" (room type 3), "exp:diesel"...
CREATE TABLE ledger_accounts (
  id         INTEGER PRIMARY KEY,
  key        TEXT    NOT NULL,
  name       TEXT    NOT NULL,
  code       TEXT    NOT NULL DEFAULT '',
  updated_at TEXT    NOT NULL
);
CREATE INDEX ledger_accounts_key ON ledger_accounts (key);

-- What was sent to QuickBooks: snapshot is the net of each account for each
-- day, in kobo, as it was sent. It stops the same days being sent twice, and
-- shows what changed afterwards, for a correction.
CREATE TABLE accounting_exports (
  id           INTEGER PRIMARY KEY,
  from_date    TEXT    NOT NULL,                 -- first day
  to_date      TEXT    NOT NULL,                 -- the day after the last one
  format       TEXT    NOT NULL,                 -- online | desktop
  detail       TEXT    NOT NULL,                 -- day | entry
  date_style   TEXT    NOT NULL,                 -- dmy | mdy
  correction   INTEGER NOT NULL DEFAULT 0,
  journals     INTEGER NOT NULL,
  total_kobo   INTEGER NOT NULL,                 -- all the debits
  snapshot     TEXT    NOT NULL,
  staff_name   TEXT    NOT NULL DEFAULT '',
  undone       INTEGER NOT NULL DEFAULT 0,
  undo_reason  TEXT    NOT NULL DEFAULT '',
  created_at   TEXT    NOT NULL,
  updated_at   TEXT    NOT NULL
);
CREATE INDEX accounting_exports_dates ON accounting_exports (from_date, to_date);
