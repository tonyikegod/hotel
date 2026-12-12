-- Sales points: bar, restaurant, pool bar...
CREATE TABLE outlets (
  id         INTEGER PRIMARY KEY,
  name       TEXT    NOT NULL,
  active     INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT    NOT NULL
);

-- Things the store holds: drinks, food ingredients, toiletries...
-- Quantities are REAL so 0.5 kg or 0.25 bottle work.
CREATE TABLE stock_items (
  id            INTEGER PRIMARY KEY,
  name          TEXT    NOT NULL UNIQUE,
  unit          TEXT    NOT NULL DEFAULT 'pcs',
  on_hand       REAL    NOT NULL DEFAULT 0,
  reorder_level REAL    NOT NULL DEFAULT 0,
  cost_kobo     INTEGER NOT NULL DEFAULT 0,
  active        INTEGER NOT NULL DEFAULT 1,
  updated_at    TEXT    NOT NULL
);

-- Every change to stock, so counts can always be explained.
CREATE TABLE stock_moves (
  id            INTEGER PRIMARY KEY,
  stock_item_id INTEGER NOT NULL REFERENCES stock_items(id),
  kind          TEXT    NOT NULL CHECK (kind IN ('receive','issue','count','sale','sale_void')),
  qty           REAL    NOT NULL,          -- signed: + into the store, - out of it
  on_hand_after REAL    NOT NULL,
  note          TEXT    NOT NULL DEFAULT '',
  ref           TEXT    NOT NULL DEFAULT '',
  staff_name    TEXT    NOT NULL DEFAULT '',
  created_at    TEXT    NOT NULL
);
CREATE INDEX stock_moves_item ON stock_moves (stock_item_id, id);

-- What is sold. A menu item can use up stock (e.g. 1 bottle of Star).
CREATE TABLE menu_items (
  id            INTEGER PRIMARY KEY,
  outlet_id     INTEGER NOT NULL REFERENCES outlets(id),
  name          TEXT    NOT NULL,
  category      TEXT    NOT NULL DEFAULT '',
  price_kobo    INTEGER NOT NULL CHECK (price_kobo >= 0),
  kitchen       INTEGER NOT NULL DEFAULT 0,  -- needs preparing (shows on kitchen screen)
  stock_item_id INTEGER REFERENCES stock_items(id),
  stock_qty     REAL    NOT NULL DEFAULT 1,
  active        INTEGER NOT NULL DEFAULT 1,
  updated_at    TEXT    NOT NULL
);

-- A bar or restaurant bill.
CREATE TABLE orders (
  id          INTEGER PRIMARY KEY,
  ref         TEXT    NOT NULL UNIQUE,
  outlet_id   INTEGER NOT NULL REFERENCES outlets(id),
  label       TEXT    NOT NULL DEFAULT '',   -- table 4, pool, room 101...
  status      TEXT    NOT NULL CHECK (status IN ('open','paid','charged','void')),
  total_kobo  INTEGER NOT NULL DEFAULT 0,
  method      TEXT    NOT NULL DEFAULT '',   -- paid: cash/pos/transfer/other
  booking_id  INTEGER REFERENCES bookings(id),-- charged to this guest's bill
  staff_id    INTEGER NOT NULL DEFAULT 0,
  staff_name  TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL,
  closed_at   TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL
);
CREATE INDEX orders_status ON orders (status, outlet_id);
CREATE INDEX orders_closed ON orders (closed_at);

CREATE TABLE order_lines (
  id             INTEGER PRIMARY KEY,
  order_id       INTEGER NOT NULL REFERENCES orders(id),
  menu_item_id   INTEGER NOT NULL REFERENCES menu_items(id),
  name           TEXT    NOT NULL,
  qty            INTEGER NOT NULL CHECK (qty > 0),
  price_kobo     INTEGER NOT NULL,
  note           TEXT    NOT NULL DEFAULT '',
  -- none (no preparing needed) | new | preparing | ready | served
  kitchen_status TEXT    NOT NULL DEFAULT 'none',
  voided         INTEGER NOT NULL DEFAULT 0,
  created_at     TEXT    NOT NULL,
  updated_at     TEXT    NOT NULL
);
CREATE INDEX order_lines_order ON order_lines (order_id);
CREATE INDEX order_lines_kitchen ON order_lines (kitchen_status);
