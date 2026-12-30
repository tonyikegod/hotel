-- The kitchen screens ask every few seconds which dishes are being worked on
-- and which were served in the last 12 hours (T135), and must not read years
-- of old orders to say so.
--
-- Dishes being worked on: this index holds only those, so it stays tiny.
CREATE INDEX order_lines_working ON order_lines (order_id)
  WHERE kitchen_status IN ('new','preparing','ready','dispatched');
-- A waiter's own open orders: also tiny.
CREATE INDEX orders_open_staff ON orders (staff_id) WHERE status = 'open';
-- Served lately. It takes the place of the index on the status alone.
DROP INDEX order_lines_kitchen;
CREATE INDEX order_lines_kitchen ON order_lines (kitchen_status, served_at);
