-- The main store owns the total less all other departments. Old stock
-- needs no copied or rounded opening moves and restores exactly as before.
CREATE TABLE departments(id INTEGER PRIMARY KEY,name TEXT NOT NULL UNIQUE COLLATE NOCASE,updated_at TEXT NOT NULL);
INSERT INTO departments VALUES (1,'Main store','2026-12-13T00:00:00Z'),(2,'Bar','2026-12-13T00:00:00Z'),(3,'Kitchen','2026-12-13T00:00:00Z'),(4,'Housekeeping','2026-12-13T00:00:00Z');
ALTER TABLE outlets ADD COLUMN department_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE stock_items ADD COLUMN category TEXT NOT NULL DEFAULT '';
ALTER TABLE menu_items ADD COLUMN recipe TEXT NOT NULL DEFAULT '[]';
ALTER TABLE order_lines ADD COLUMN ingredients TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN department_id INTEGER NOT NULL DEFAULT 1;

CREATE TABLE stock_requests(
 id INTEGER PRIMARY KEY, item_id INTEGER NOT NULL REFERENCES stock_items(id), department_id INTEGER NOT NULL REFERENCES departments(id),
 units INTEGER NOT NULL, status TEXT NOT NULL, requested_by TEXT NOT NULL, handled_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE stock_journal(
 id INTEGER PRIMARY KEY,item_id INTEGER NOT NULL REFERENCES stock_items(id),
 department_id INTEGER NOT NULL REFERENCES departments(id), units INTEGER NOT NULL, kind TEXT NOT NULL, note TEXT NOT NULL, staff_name TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE INDEX department_item ON stock_journal(item_id,department_id);
CREATE INDEX department_period ON stock_journal(created_at);
