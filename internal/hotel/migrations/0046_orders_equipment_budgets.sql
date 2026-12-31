-- Orders to suppliers, the equipment list, budgets, and what a manager said
-- about a cash difference (T223). Only approved journals and suppliers' bills
-- are in the books: an order, a delivery or a budget never is.
CREATE TABLE purchase_orders (
  id            INTEGER PRIMARY KEY,
  party_id      INTEGER NOT NULL REFERENCES ledger_parties(id),
  number        TEXT    NOT NULL UNIQUE,        -- PO-2026-0001
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','refused','closed')),
  account       TEXT    NOT NULL,               -- what it is for, in the books
  memo          TEXT    NOT NULL DEFAULT '',
  wanted_on     TEXT    NOT NULL DEFAULT '',
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_name TEXT    NOT NULL DEFAULT '',
  approved_at   TEXT    NOT NULL DEFAULT '',
  end_reason    TEXT    NOT NULL DEFAULT '',
  end_name      TEXT    NOT NULL DEFAULT '',
  request_id    TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE INDEX purchase_orders_party ON purchase_orders (party_id);
CREATE UNIQUE INDEX purchase_orders_request ON purchase_orders (request_id) WHERE request_id != '';

CREATE TABLE purchase_lines (
  id            INTEGER PRIMARY KEY,
  order_id      INTEGER NOT NULL REFERENCES purchase_orders(id),
  stock_item_id INTEGER NOT NULL DEFAULT 0,     -- 0: not something the store holds
  name          TEXT    NOT NULL,
  unit          TEXT    NOT NULL DEFAULT '',
  qty           INTEGER NOT NULL CHECK (qty > 0),        -- thousandths
  price_kobo    INTEGER NOT NULL CHECK (price_kobo >= 0) -- for one
);
CREATE INDEX purchase_lines_order ON purchase_lines (order_id);

CREATE TABLE purchase_receipts (
  id         INTEGER PRIMARY KEY,
  line_id    INTEGER NOT NULL REFERENCES purchase_lines(id),
  qty        INTEGER NOT NULL CHECK (qty != 0), -- thousandths; less than 0 was sent back
  note       TEXT    NOT NULL DEFAULT '',
  staff_name TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL
);
CREATE INDEX purchase_receipts_line ON purchase_receipts (line_id);
CREATE TRIGGER purchase_lines_keep BEFORE UPDATE ON purchase_lines WHEN
  NEW.order_id != OLD.order_id OR NEW.qty != OLD.qty OR NEW.price_kobo != OLD.price_kobo OR NEW.name != OLD.name OR NEW.stock_item_id != OLD.stock_item_id
BEGIN SELECT RAISE(ABORT, 'an order is refused or closed, not changed'); END;
CREATE TRIGGER purchase_receipts_keep BEFORE UPDATE ON purchase_receipts WHEN NEW.line_id != OLD.line_id OR NEW.qty != OLD.qty
BEGIN SELECT RAISE(ABORT, 'a delivery is not changed'); END;

ALTER TABLE party_docs ADD COLUMN order_id INTEGER NOT NULL DEFAULT 0;   -- the order a supplier's bill is for
ALTER TABLE party_docs ADD COLUMN match_note TEXT NOT NULL DEFAULT '';   -- how it differs from what was delivered
CREATE INDEX party_docs_order ON party_docs (order_id) WHERE order_id != 0;

-- What made a journal by itself, such as dep:2026-12. One at a time counts.
ALTER TABLE journals ADD COLUMN source TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX journals_source ON journals (source) WHERE source != '' AND status != 'discarded' AND reversed_by = 0;

CREATE TABLE ledger_assets (
  id            INTEGER PRIMARY KEY,
  name          TEXT    NOT NULL,
  account       TEXT    NOT NULL,               -- where its cost is
  dep_account   TEXT    NOT NULL,               -- where the value used up is
  cost_kobo     INTEGER NOT NULL CHECK (cost_kobo > 0),
  end_kobo      INTEGER NOT NULL DEFAULT 0 CHECK (end_kobo >= 0 AND end_kobo <= cost_kobo), -- worth at the end of its life
  before_kobo   INTEGER NOT NULL DEFAULT 0 CHECK (before_kobo >= 0), -- used up before these books began
  months        INTEGER NOT NULL CHECK (months > 0),  -- over how many months the rest is used up
  first_month   TEXT    NOT NULL,               -- the first of them, YYYY-MM
  bought_on     TEXT    NOT NULL,
  place         TEXT    NOT NULL DEFAULT '',
  serial        TEXT    NOT NULL DEFAULT '',
  note          TEXT    NOT NULL DEFAULT '',
  dropped       INTEGER NOT NULL DEFAULT 0,     -- entered by mistake
  created_name  TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
-- What each month's journal took off each thing. It counts while its journal
-- does.
CREATE TABLE ledger_asset_months (
  id         INTEGER PRIMARY KEY,
  asset_id   INTEGER NOT NULL REFERENCES ledger_assets(id),
  journal_id INTEGER NOT NULL REFERENCES journals(id),
  month      TEXT    NOT NULL,
  kobo       INTEGER NOT NULL
);
CREATE INDEX ledger_asset_months_asset ON ledger_asset_months (asset_id);

CREATE TABLE ledger_budgets (
  id            INTEGER PRIMARY KEY,
  year          INTEGER NOT NULL,               -- the financial year that starts in it
  version       INTEGER NOT NULL,
  status        TEXT    NOT NULL CHECK (status IN ('waiting','approved','replaced')),
  note          TEXT    NOT NULL DEFAULT '',
  created_by    INTEGER NOT NULL DEFAULT 0,
  created_name  TEXT    NOT NULL DEFAULT '',
  approved_name TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL,
  UNIQUE (year, version)
);
CREATE TABLE ledger_budget_lines (
  id        INTEGER PRIMARY KEY,
  budget_id INTEGER NOT NULL REFERENCES ledger_budgets(id),
  account   TEXT    NOT NULL,
  month     INTEGER NOT NULL CHECK (month BETWEEN 1 AND 12), -- of the financial year
  kobo      INTEGER NOT NULL
);
CREATE INDEX ledger_budget_lines_budget ON ledger_budget_lines (budget_id);

-- What a manager decided about a shift whose cash was over or short.
ALTER TABLE shifts ADD COLUMN review      TEXT NOT NULL DEFAULT '';  -- '' | accepted | recover
ALTER TABLE shifts ADD COLUMN review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE shifts ADD COLUMN review_name TEXT NOT NULL DEFAULT '';
ALTER TABLE shifts ADD COLUMN review_at   TEXT NOT NULL DEFAULT '';
