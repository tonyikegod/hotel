-- Reports read what was sold between two dates. With only (status, outlet_id)
-- and (closed_at) to choose from, SQLite took every order the hotel ever sold
-- and threw away the ones outside the dates, so even one day's report got
-- slower each month (T237). These find the days straight away and hold the
-- figures themselves, so the orders needn't be opened.
CREATE INDEX orders_sold ON orders (status, closed_at, outlet_id, subtotal_kobo, total_kobo, charged_kobo, booking_id);

-- What was paid for an order, and what was paid between two dates by method.
-- Each starts with the column of the index it replaces.
CREATE INDEX order_payments_of ON order_payments (order_id, method, amount_kobo);
CREATE INDEX order_payments_taken ON order_payments (created_at, method, amount_kobo);
DROP INDEX order_payments_order;
DROP INDEX order_payments_created;

-- What each department holds is the sum of all that moved in and out of it.
CREATE INDEX stock_journal_held ON stock_journal (department_id, item_id, units, kind, created_at);
