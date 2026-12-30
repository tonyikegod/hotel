-- Bank statements checked against the books (T200). Nothing here is money:
-- it only says which line of the bank's statement is which entry in the
-- books. Neither a statement nor a match ever posts anything.
CREATE TABLE bank_statements (
  id             INTEGER PRIMARY KEY,
  account        TEXT    NOT NULL,             -- the bank account in the books, by key
  from_date      TEXT    NOT NULL,
  to_date        TEXT    NOT NULL,             -- not included
  opening_kobo   INTEGER NOT NULL,
  closing_kobo   INTEGER NOT NULL,
  digest         TEXT    NOT NULL,             -- SHA-256 of the file, so it can't come in twice
  file_name      TEXT    NOT NULL DEFAULT '',
  status         TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'agreed', 'undone')),
  books_kobo     INTEGER NOT NULL DEFAULT 0,   -- what the books said when it was agreed
  waiting_kobo   INTEGER NOT NULL DEFAULT 0,   -- in the books then, not yet at the bank
  undo_reason    TEXT    NOT NULL DEFAULT '',
  created_name   TEXT    NOT NULL DEFAULT '',
  agreed_name    TEXT    NOT NULL DEFAULT '',
  agreed_at      TEXT    NOT NULL DEFAULT '',
  created_at     TEXT    NOT NULL,
  updated_at     TEXT    NOT NULL,
  CHECK (from_date < to_date)
);
CREATE UNIQUE INDEX bank_statements_file ON bank_statements (account, digest) WHERE status != 'undone';

CREATE TABLE bank_lines (
  id           INTEGER PRIMARY KEY,
  statement_id INTEGER NOT NULL REFERENCES bank_statements(id),
  n            INTEGER NOT NULL,               -- its row in the file
  date         TEXT    NOT NULL,
  reference    TEXT    NOT NULL DEFAULT '',
  details      TEXT    NOT NULL DEFAULT '',
  kobo         INTEGER NOT NULL CHECK (kobo != 0) -- money in is more than 0
);
CREATE INDEX bank_lines_statement ON bank_lines (statement_id);

CREATE TABLE bank_matches (
  id         INTEGER PRIMARY KEY,
  line_id    INTEGER NOT NULL REFERENCES bank_lines(id),
  source     TEXT    NOT NULL,                 -- the entry in the books: payment:12, sale:7, journal:3
  kobo       INTEGER NOT NULL CHECK (kobo != 0),
  made_name  TEXT    NOT NULL DEFAULT '',
  undone     INTEGER NOT NULL DEFAULT 0,
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX bank_matches_line ON bank_matches (line_id);
CREATE INDEX bank_matches_source ON bank_matches (source) WHERE undone = 0;

CREATE TRIGGER bank_statements_keep BEFORE UPDATE ON bank_statements WHEN
  NEW.account != OLD.account OR NEW.from_date != OLD.from_date OR NEW.to_date != OLD.to_date OR
  NEW.opening_kobo != OLD.opening_kobo OR NEW.closing_kobo != OLD.closing_kobo OR NEW.digest != OLD.digest OR
  OLD.status = 'undone' AND NEW.status != 'undone' OR OLD.status = 'agreed' AND NEW.status = 'open'
BEGIN SELECT RAISE(ABORT, 'a bank statement cannot be changed'); END;
CREATE TRIGGER bank_lines_keep BEFORE UPDATE ON bank_lines WHEN
  NEW.statement_id != OLD.statement_id OR NEW.date != OLD.date OR NEW.kobo != OLD.kobo OR NEW.reference != OLD.reference OR NEW.details != OLD.details
BEGIN SELECT RAISE(ABORT, 'a bank statement cannot be changed'); END;
CREATE TRIGGER bank_matches_keep BEFORE UPDATE ON bank_matches WHEN
  NEW.line_id != OLD.line_id OR NEW.source != OLD.source OR NEW.kobo != OLD.kobo OR OLD.undone = 1 AND NEW.undone = 0
BEGIN SELECT RAISE(ABORT, 'a match is undone, not changed'); END;
