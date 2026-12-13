-- created_at is the time the dish was sent. Old timings are unknown.
ALTER TABLE order_lines ADD COLUMN started_at TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN ready_at TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN served_at TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN dispatched_at TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN runner TEXT NOT NULL DEFAULT '';
ALTER TABLE order_lines ADD COLUMN delivered_at TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN room_service INTEGER NOT NULL DEFAULT 0;
CREATE INDEX kitchen_day ON order_lines(created_at) WHERE kitchen_status <> 'none';
