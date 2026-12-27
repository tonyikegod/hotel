-- The full ledger (T164). Entries for daily work are still worked out from
-- bills, orders, expenses and shifts (0039). These tables hold what can't be
-- worked out: opening balances, corrections, money moved, equipment, loans;
-- and the figures of the months that were closed.

-- A hotel's own accounts, beside the ones the app comes with. key says which
-- account it is and never changes; name and number can.
ALTER TABLE ledger_accounts ADD COLUMN type TEXT NOT NULL DEFAULT '';       -- '' keeps the usual kind
ALTER TABLE ledger_accounts ADD COLUMN active INTEGER NOT NULL DEFAULT 1;
ALTER TABLE ledger_accounts ADD COLUMN custom INTEGER NOT NULL DEFAULT 0;   -- made by the hotel

CREATE TABLE ledger_settings (
  id          INTEGER PRIMARY KEY CHECK (id = 1),
  year_month  INTEGER NOT NULL DEFAULT 1,       -- the month the financial year starts in
  two_people  INTEGER NOT NULL DEFAULT 0,       -- whoever wrote a journal can't approve it
  updated_at  TEXT    NOT NULL
);

CREATE TABLE journals (
  id           INTEGER PRIMARY KEY,
  number       TEXT    NOT NULL UNIQUE,         -- JV-2026-0001
  date         TEXT    NOT NULL,
  kind         TEXT    NOT NULL,                -- opening | general | transfer | adjusting | late
  memo         TEXT    NOT NULL,
  status       TEXT    NOT NULL,                -- draft | waiting | posted | discarded
  total_kobo   INTEGER NOT NULL DEFAULT 0,      -- all its debits
  reversal_of  INTEGER NOT NULL DEFAULT 0,      -- the journal this one takes back
  reversed_by  INTEGER NOT NULL DEFAULT 0,
  note         TEXT    NOT NULL DEFAULT '',     -- why it was sent back, reversed or discarded
  created_by   INTEGER NOT NULL DEFAULT 0,
  created_name TEXT    NOT NULL DEFAULT '',
  posted_by    INTEGER NOT NULL DEFAULT 0,
  posted_name  TEXT    NOT NULL DEFAULT '',
  created_at   TEXT    NOT NULL,
  posted_at    TEXT    NOT NULL DEFAULT '',
  updated_at   TEXT    NOT NULL
);
CREATE INDEX journals_date ON journals (status, date);
-- A journal can be taken back once.
CREATE UNIQUE INDEX journals_reversal ON journals (reversal_of) WHERE reversal_of != 0;

CREATE TABLE journal_lines (
  id          INTEGER PRIMARY KEY,
  journal_id  INTEGER NOT NULL REFERENCES journals(id),
  account     TEXT    NOT NULL,                 -- the account's key
  kobo        INTEGER NOT NULL CHECK (kobo != 0), -- more than 0 is a debit
  memo        TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX journal_lines_journal ON journal_lines (journal_id);

-- What was posted stays as it was, whatever a later release gets wrong. An
-- update that changes nothing (the same change copied twice) is let through.
CREATE TRIGGER journals_keep BEFORE UPDATE ON journals WHEN OLD.status = 'posted' AND (
  NEW.status != 'posted' OR NEW.date != OLD.date OR NEW.number != OLD.number OR NEW.kind != OLD.kind OR
  NEW.total_kobo != OLD.total_kobo OR NEW.memo != OLD.memo OR NEW.reversal_of != OLD.reversal_of OR
  NEW.created_by != OLD.created_by OR NEW.posted_by != OLD.posted_by OR NEW.posted_at != OLD.posted_at)
BEGIN SELECT RAISE(ABORT, 'a posted journal cannot be changed'); END;
CREATE TRIGGER journals_stay BEFORE DELETE ON journals WHEN OLD.status = 'posted'
BEGIN SELECT RAISE(ABORT, 'a posted journal cannot be deleted'); END;
CREATE TRIGGER journal_lines_keep BEFORE UPDATE ON journal_lines
  WHEN (NEW.account != OLD.account OR NEW.kobo != OLD.kobo OR NEW.journal_id != OLD.journal_id)
  AND (SELECT status FROM journals WHERE id = OLD.journal_id) = 'posted'
BEGIN SELECT RAISE(ABORT, 'a posted journal cannot be changed'); END;
CREATE TRIGGER journal_lines_stay BEFORE DELETE ON journal_lines
  WHEN (SELECT status FROM journals WHERE id = OLD.journal_id) = 'posted'
BEGIN SELECT RAISE(ABORT, 'a posted journal cannot be changed'); END;

-- Closed months. days is the net of each account for each day, balances what
-- each account stood at when the period ended, guests what each booking owed.
CREATE TABLE ledger_closes (
  id            INTEGER PRIMARY KEY,
  from_date     TEXT    NOT NULL,
  to_date       TEXT    NOT NULL,               -- the day after the last one
  days          TEXT    NOT NULL,
  balances      TEXT    NOT NULL,
  guests        TEXT    NOT NULL,
  profit_kobo   INTEGER NOT NULL,
  note          TEXT    NOT NULL DEFAULT '',
  closed_name   TEXT    NOT NULL DEFAULT '',
  reopened      INTEGER NOT NULL DEFAULT 0,
  reopen_reason TEXT    NOT NULL DEFAULT '',
  reopened_name TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE INDEX ledger_closes_dates ON ledger_closes (reopened, to_date);
