-- Hotel events (T28): things that happen at the hotel and may need an alert
-- (check-in, low stock, power tamper...). The hotel PC never calls Telegram
-- or SMS itself (rule 1): events reach the VPS through the change log and
-- the VPS sends the alerts. Append-only and replicated.
CREATE TABLE events (
  id         INTEGER PRIMARY KEY,
  kind       TEXT NOT NULL,
  subject    TEXT NOT NULL DEFAULT '',
  details    TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
