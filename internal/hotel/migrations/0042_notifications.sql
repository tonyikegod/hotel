-- In-app notifications for staff (T27).
-- Numbered 0042 in Agent A's working range; renamed to the next free number
-- before merge.
--
-- These stay at the hotel: they are not in the replicated list, so they are
-- never copied to the VPS (and a restored PC starts with none). They are
-- short-lived: anything older than 30 days is removed.

-- A notification goes to every member of staff with one of its roles
-- (roles: ",admin,frontdesk,"), or to one person (staff_id, roles '').
CREATE TABLE notifications (
  id         INTEGER PRIMARY KEY,
  kind       TEXT    NOT NULL,
  roles      TEXT    NOT NULL DEFAULT '',
  staff_id   INTEGER NOT NULL DEFAULT 0,
  title      TEXT    NOT NULL,
  body       TEXT    NOT NULL DEFAULT '',
  link       TEXT    NOT NULL DEFAULT '',   -- a page of the staff app, e.g. #/booking/HMS-1234
  -- Set for things that must be told once only (a guest overdue on a day).
  once_key   TEXT,
  created_at TEXT    NOT NULL
);
CREATE UNIQUE INDEX notifications_once ON notifications (once_key) WHERE once_key IS NOT NULL;
CREATE INDEX notifications_created ON notifications (created_at);

-- What each person has read or removed from their own list.
CREATE TABLE notification_reads (
  notification_id INTEGER NOT NULL REFERENCES notifications(id) ON DELETE CASCADE,
  staff_id        INTEGER NOT NULL,
  read_at         TEXT    NOT NULL,
  deleted         INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (notification_id, staff_id)
);
