-- T132: every guest register PDF the hotel makes, so a printed copy can be
-- checked. The QR code on the paper leads to a page on ghms.ng that finds
-- the code here (on the VPS copy) and shows which hotel made it, for which
-- night, when and by whom, how many guests and its fingerprint. No guest
-- details are kept here. Append-only.
CREATE TABLE register_prints (
  id          INTEGER PRIMARY KEY,
  code        TEXT    NOT NULL UNIQUE,
  kind        TEXT    NOT NULL,             -- night | arrivals
  night       TEXT    NOT NULL DEFAULT '',  -- YYYY-MM-DD
  date_from   TEXT    NOT NULL DEFAULT '',
  date_to     TEXT    NOT NULL DEFAULT '',
  guests      INTEGER NOT NULL DEFAULT 0,
  bookings    INTEGER NOT NULL DEFAULT 0,
  fingerprint TEXT    NOT NULL,
  prepared_by TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL
);
