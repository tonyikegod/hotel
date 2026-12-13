-- End of day (night audit). One row per closed hotel day, written once and
-- never changed: the day's figures as they stood when it was closed, the
-- bookings the desk marked as no-shows, guests left open because they were
-- still expected, and guests still in after their departure date.
CREATE TABLE day_closes (
  id          INTEGER PRIMARY KEY,
  date        TEXT    NOT NULL UNIQUE,         -- the hotel day closed, YYYY-MM-DD
  closed_by   TEXT    NOT NULL,                -- staff name, or "system" for the automatic close
  automatic   INTEGER NOT NULL DEFAULT 0,
  totals      TEXT    NOT NULL,                -- JSON: the day's report, frozen
  no_shows    TEXT    NOT NULL DEFAULT '[]',   -- JSON: bookings marked as no-shows
  not_arrived TEXT    NOT NULL DEFAULT '[]',   -- JSON: unarrived bookings left open
  overstays   TEXT    NOT NULL DEFAULT '[]',   -- JSON: guests still in after their departure date
  created_at  TEXT    NOT NULL
);
