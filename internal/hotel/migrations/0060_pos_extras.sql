-- POS extras (T22): menu categories, restaurant tables, held orders,
-- discounts, split payments and shop sales.
-- Numbered 0060 in this task's working range; renamed to the next free
-- number before merge.

-- Menu categories per outlet. menu_items.category (text) is kept in step
-- with the category's name, because reports group by it.
CREATE TABLE menu_categories (
  id         INTEGER PRIMARY KEY,
  outlet_id  INTEGER NOT NULL REFERENCES outlets(id),
  name       TEXT    NOT NULL,
  sort       INTEGER NOT NULL DEFAULT 0,
  active     INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT    NOT NULL
);
-- Names are unique per outlet, checked in Go (a unique index could stop a
-- VPS copy applying changes if the two sides ever numbered rows apart).
CREATE INDEX menu_categories_outlet ON menu_categories (outlet_id, sort);

ALTER TABLE menu_items ADD COLUMN category_id INTEGER REFERENCES menu_categories(id);
-- A shop or minibar item: sold straight from stock, refused when there is
-- none left (unless the hotel allows selling into negative stock).
ALTER TABLE menu_items ADD COLUMN shop INTEGER NOT NULL DEFAULT 0;

-- Every existing text category becomes a category of its outlet.
INSERT INTO menu_categories (outlet_id, name, sort, active, updated_at)
  SELECT outlet_id, category, 0, 1, strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
  FROM menu_items WHERE category != '' GROUP BY outlet_id, category;
UPDATE menu_items SET category_id = (SELECT c.id FROM menu_categories c
  WHERE c.outlet_id = menu_items.outlet_id AND c.name = menu_items.category)
  WHERE category != '';

-- Restaurant tables.
CREATE TABLE restaurant_tables (
  id         INTEGER PRIMARY KEY,
  outlet_id  INTEGER NOT NULL REFERENCES outlets(id),
  name       TEXT    NOT NULL,
  seats      INTEGER NOT NULL DEFAULT 0,
  active     INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT    NOT NULL
);
CREATE INDEX restaurant_tables_outlet ON restaurant_tables (outlet_id);  -- names unique per outlet, checked in Go

ALTER TABLE orders ADD COLUMN table_id INTEGER REFERENCES restaurant_tables(id);
-- At most one open order per table (also checked in the same write).
CREATE UNIQUE INDEX orders_open_table ON orders (table_id) WHERE status = 'open' AND table_id IS NOT NULL;

-- Held ("parked") orders: still open, set aside with a label.
ALTER TABLE orders ADD COLUMN held INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN held_label TEXT NOT NULL DEFAULT '';

-- Discounts: a fixed amount or a rate in basis points, with a reason.
-- subtotal_kobo is the lines; total_kobo stays what the guest pays
-- (subtotal less the discount, never below 0), so reports keep working.
ALTER TABLE orders ADD COLUMN subtotal_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN discount_kobo INTEGER NOT NULL DEFAULT 0;   -- a fixed amount asked for
ALTER TABLE orders ADD COLUMN discount_bp INTEGER NOT NULL DEFAULT 0;     -- or a rate (750 = 7.5%)
ALTER TABLE orders ADD COLUMN discount_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN discount_by TEXT NOT NULL DEFAULT '';
UPDATE orders SET subtotal_kobo = total_kobo;

-- How much of the order went on a room bill (all of it for a charged
-- order; one part of a split bill). The rest was paid: see order_payments.
ALTER TABLE orders ADD COLUMN charged_kobo INTEGER NOT NULL DEFAULT 0;
UPDATE orders SET charged_kobo = total_kobo WHERE status = 'charged';

-- Every payment taken at the POS, one row per method used (a split bill
-- has several). Never edited or deleted: the cashier close-out (T16) adds
-- them up by method.
CREATE TABLE order_payments (
  id          INTEGER PRIMARY KEY,
  order_id    INTEGER NOT NULL REFERENCES orders(id),
  method      TEXT    NOT NULL CHECK (method IN ('cash', 'pos', 'transfer', 'other')),
  amount_kobo INTEGER NOT NULL CHECK (amount_kobo > 0),
  staff_id    INTEGER NOT NULL DEFAULT 0,
  staff_name  TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL
);
CREATE INDEX order_payments_order ON order_payments (order_id);
CREATE INDEX order_payments_created ON order_payments (created_at);

-- One row for every order already paid. The rows added here (and the
-- categories above) are written to the change log once by the hotel core
-- after migrating (logBackfills), so the VPS copy gets exactly the hotel's.
INSERT INTO order_payments (order_id, method, amount_kobo, staff_id, staff_name, created_at)
  SELECT id, CASE WHEN method IN ('cash', 'pos', 'transfer') THEN method ELSE 'other' END,
         total_kobo, staff_id, staff_name, closed_at
  FROM orders WHERE status = 'paid' AND total_kobo > 0;
