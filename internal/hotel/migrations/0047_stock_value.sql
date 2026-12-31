-- What the store holds in money (T225), profit by department (T226) and the
-- month's salaries by department (T227). Stock value and profit by department
-- are worked out beside the books and never change them.
ALTER TABLE stock_journal ADD COLUMN ref TEXT NOT NULL DEFAULT '';   -- the order or delivery it belongs to

-- A count somebody signed, with what it cost. Everything after after_id is
-- worked out from it.
CREATE TABLE stock_openings (
  id            INTEGER PRIMARY KEY,
  date          TEXT    NOT NULL,
  after_id      INTEGER NOT NULL,               -- the last stock_journal row it includes
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','refused')),
  note          TEXT    NOT NULL DEFAULT '',
  total_kobo    INTEGER NOT NULL,
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_name TEXT    NOT NULL DEFAULT '',
  end_reason    TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE TABLE stock_opening_lines (
  id         INTEGER PRIMARY KEY,
  opening_id INTEGER NOT NULL REFERENCES stock_openings(id),
  item_id    INTEGER NOT NULL REFERENCES stock_items(id),
  units      INTEGER NOT NULL CHECK (units > 0),  -- thousandths
  kobo       INTEGER NOT NULL CHECK (kobo >= 0)   -- for all of them
);
CREATE INDEX stock_opening_lines_opening ON stock_opening_lines (opening_id);
CREATE TRIGGER stock_opening_lines_keep BEFORE UPDATE ON stock_opening_lines WHEN NEW.units != OLD.units OR NEW.kobo != OLD.kobo OR NEW.item_id != OLD.item_id OR NEW.opening_id != OLD.opening_id
BEGIN SELECT RAISE(ABORT, 'a signed count is replaced by a new one, not changed'); END;

-- What a delivery cost. From an order it is the order's price; otherwise
-- somebody types it. It is never today's price.
CREATE TABLE stock_costs (
  id         INTEGER PRIMARY KEY,
  journal_id INTEGER NOT NULL REFERENCES stock_journal(id),
  kobo       INTEGER NOT NULL,                  -- less than 0: sent back
  source     TEXT    NOT NULL CHECK (source IN ('order','typed')),
  note       TEXT    NOT NULL DEFAULT '',
  staff_name TEXT    NOT NULL DEFAULT '',
  undone     INTEGER NOT NULL DEFAULT 0,
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE UNIQUE INDEX stock_costs_one ON stock_costs (journal_id) WHERE undone = 0;
CREATE TRIGGER stock_costs_keep BEFORE UPDATE ON stock_costs WHEN NEW.kobo != OLD.kobo OR NEW.journal_id != OLD.journal_id OR OLD.undone = 1 AND NEW.undone = 0
BEGIN SELECT RAISE(ABORT, 'a cost is taken back and typed again, not changed'); END;

-- Which part of the books each category of stock belongs to, and which costs
-- are stock bought. A change is a new version.
CREATE TABLE stock_policies (
  id            INTEGER PRIMARY KEY,
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','refused','replaced')),
  parts         TEXT    NOT NULL,               -- {"category": "food"}
  bought        TEXT    NOT NULL,               -- ["exp:food and drinks"]
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_name TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);

-- How accounts are shared among the departments that earn. Rules count from a
-- day on, so an older month keeps the ones it had.
CREATE TABLE share_rules (
  id            INTEGER PRIMARY KEY,
  from_date     TEXT    NOT NULL,
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','refused')),
  spread        TEXT    NOT NULL CHECK (spread IN ('none','income')), -- what happens to shared costs
  note          TEXT    NOT NULL DEFAULT '',
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_name TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE TABLE share_rule_lines (
  id      INTEGER PRIMARY KEY,
  rule_id INTEGER NOT NULL REFERENCES share_rules(id),
  account TEXT    NOT NULL,
  centre  TEXT    NOT NULL,
  bp      INTEGER NOT NULL CHECK (bp > 0 AND bp <= 10000)
);
CREATE INDEX share_rule_lines_rule ON share_rule_lines (rule_id);
CREATE TRIGGER share_rule_lines_keep BEFORE UPDATE ON share_rule_lines WHEN NEW.bp != OLD.bp OR NEW.centre != OLD.centre OR NEW.account != OLD.account OR NEW.rule_id != OLD.rule_id
BEGIN SELECT RAISE(ABORT, 'a rule is replaced by a new one, not changed'); END;

-- One month's salaries, by department, with the journal made from them. No
-- person's name or pay is kept here.
CREATE TABLE payroll_lines (
  id             INTEGER PRIMARY KEY,
  journal_id     INTEGER NOT NULL REFERENCES journals(id),
  month          TEXT    NOT NULL,
  centre         TEXT    NOT NULL,
  people         INTEGER NOT NULL DEFAULT 0,
  gross_kobo     INTEGER NOT NULL CHECK (gross_kobo >= 0),
  paye_kobo      INTEGER NOT NULL DEFAULT 0 CHECK (paye_kobo >= 0),
  pension_kobo   INTEGER NOT NULL DEFAULT 0 CHECK (pension_kobo >= 0),  -- kept back from staff
  nhf_kobo       INTEGER NOT NULL DEFAULT 0 CHECK (nhf_kobo >= 0),
  advance_kobo   INTEGER NOT NULL DEFAULT 0 CHECK (advance_kobo >= 0),  -- salary paid ahead, taken back
  employer_kobo  INTEGER NOT NULL DEFAULT 0 CHECK (employer_kobo >= 0)  -- the hotel's own pension share
);
CREATE INDEX payroll_lines_journal ON payroll_lines (journal_id);
CREATE TRIGGER payroll_lines_keep BEFORE UPDATE ON payroll_lines BEGIN SELECT RAISE(ABORT, 'a payroll is reversed and written again, not changed'); END;
