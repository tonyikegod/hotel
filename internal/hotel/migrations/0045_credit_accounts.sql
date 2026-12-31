-- Companies that pay later and suppliers who are paid later (T222). Each has
-- an account with the hotel. What moves on it is a record here, and the books
-- work their entries out from these records like from any other (books.go):
-- nothing is copied into a second ledger.
CREATE TABLE ledger_parties (
  id           INTEGER PRIMARY KEY,
  kind         TEXT    NOT NULL CHECK (kind IN ('company','supplier')),
  name         TEXT    NOT NULL,
  phone        TEXT    NOT NULL DEFAULT '',
  email        TEXT    NOT NULL DEFAULT '',
  address      TEXT    NOT NULL DEFAULT '',
  tax_no       TEXT    NOT NULL DEFAULT '',
  control      TEXT    NOT NULL,                -- the account in the books their total is in
  terms_days   INTEGER NOT NULL DEFAULT 0,      -- days to pay
  limit_kobo   INTEGER NOT NULL DEFAULT 0 CHECK (limit_kobo >= 0), -- the most a company may owe; 0: nothing yet
  note         TEXT    NOT NULL DEFAULT '',
  active       INTEGER NOT NULL DEFAULT 1,
  created_at   TEXT    NOT NULL,
  updated_at   TEXT    NOT NULL
);
CREATE UNIQUE INDEX ledger_parties_name ON ledger_parties (kind, lower(name));

CREATE TABLE party_docs (
  id            INTEGER PRIMARY KEY,
  party_id      INTEGER NOT NULL REFERENCES ledger_parties(id),
  number        TEXT    NOT NULL UNIQUE,        -- CA-2026-0001
  -- company:  charge (a guest's bill), opening, receipt, credit, writeoff
  -- supplier: bill, opening, payment, credit
  kind          TEXT    NOT NULL CHECK (kind IN ('charge','bill','opening','receipt','payment','credit','writeoff')),
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','refused','undone')),
  date          TEXT    NOT NULL,
  due_date      TEXT    NOT NULL DEFAULT '',
  kobo          INTEGER NOT NULL CHECK (kobo > 0),
  held_kobo     INTEGER NOT NULL DEFAULT 0 CHECK (held_kobo >= 0 AND held_kobo < kobo), -- withholding tax kept back from a payment
  account       TEXT    NOT NULL DEFAULT '',    -- the money account, or what a supplier's bill was for
  their_ref     TEXT    NOT NULL DEFAULT '',    -- their invoice or payment number
  memo          TEXT    NOT NULL DEFAULT '',
  booking_id    INTEGER NOT NULL DEFAULT 0,
  expense_id    INTEGER NOT NULL DEFAULT 0,
  disputed      TEXT    NOT NULL DEFAULT '',    -- why, when they don't agree with it
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_by   INTEGER NOT NULL DEFAULT 0,
  approved_name TEXT    NOT NULL DEFAULT '',
  approved_at   TEXT    NOT NULL DEFAULT '',
  end_reason    TEXT    NOT NULL DEFAULT '',    -- why it was refused or undone
  end_name      TEXT    NOT NULL DEFAULT '',
  request_id    TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE INDEX party_docs_party ON party_docs (party_id, date);
CREATE INDEX party_docs_date ON party_docs (date) WHERE status = 'approved';
CREATE INDEX party_docs_booking ON party_docs (booking_id) WHERE booking_id != 0;
CREATE UNIQUE INDEX party_docs_request ON party_docs (request_id) WHERE request_id != '';
-- The same supplier's invoice can't be entered twice.
CREATE UNIQUE INDEX party_docs_theirs ON party_docs (party_id, lower(their_ref)) WHERE kind = 'bill' AND their_ref != '' AND status IN ('waiting','approved');

-- Which payment, credit or write-off settles which bill, and how much of it.
CREATE TABLE party_allocs (
  id         INTEGER PRIMARY KEY,
  from_doc   INTEGER NOT NULL REFERENCES party_docs(id),
  to_doc     INTEGER NOT NULL REFERENCES party_docs(id),
  kobo       INTEGER NOT NULL CHECK (kobo > 0),
  undone     INTEGER NOT NULL DEFAULT 0,
  made_name  TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX party_allocs_from ON party_allocs (from_doc) WHERE undone = 0;
CREATE INDEX party_allocs_to ON party_allocs (to_doc) WHERE undone = 0;

-- What was approved keeps its figures; it can only be undone, with a reason.
CREATE TRIGGER party_docs_keep BEFORE UPDATE ON party_docs WHEN OLD.status != 'waiting' AND (
  NEW.party_id != OLD.party_id OR NEW.number != OLD.number OR NEW.kind != OLD.kind OR NEW.date != OLD.date OR NEW.kobo != OLD.kobo OR
  NEW.held_kobo != OLD.held_kobo OR NEW.account != OLD.account OR NEW.booking_id != OLD.booking_id OR NEW.expense_id != OLD.expense_id OR
  NEW.created_by != OLD.created_by OR NEW.approved_by != OLD.approved_by OR
  NEW.status != OLD.status AND NOT (OLD.status = 'approved' AND NEW.status = 'undone'))
BEGIN SELECT RAISE(ABORT, 'an approved record cannot be changed'); END;
CREATE TRIGGER party_docs_stay BEFORE DELETE ON party_docs BEGIN SELECT RAISE(ABORT, 'a record is undone, not deleted'); END;
CREATE TRIGGER party_allocs_keep BEFORE UPDATE ON party_allocs WHEN
  NEW.from_doc != OLD.from_doc OR NEW.to_doc != OLD.to_doc OR NEW.kobo != OLD.kobo OR OLD.undone = 1 AND NEW.undone = 0
BEGIN SELECT RAISE(ABORT, 'a settlement is undone, not changed'); END;
