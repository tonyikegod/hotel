-- One hotel's operational data. The same schema is used:
--   * on the hotel's own server (the source of truth), and
--   * on the VPS, as that hotel's replica (or as its primary in cloud-only mode).
-- Money is stored in kobo (integer) to avoid floating-point rounding.
-- Dates are 'YYYY-MM-DD'; timestamps are RFC 3339 UTC.

CREATE TABLE room_types (
  id          INTEGER PRIMARY KEY,
  name        TEXT    NOT NULL,
  description TEXT    NOT NULL DEFAULT '',
  capacity    INTEGER NOT NULL DEFAULT 2 CHECK (capacity > 0),
  rate_kobo   INTEGER NOT NULL CHECK (rate_kobo >= 0),
  sell_online INTEGER NOT NULL DEFAULT 1,
  updated_at  TEXT    NOT NULL
);

CREATE TABLE rooms (
  id           INTEGER PRIMARY KEY,
  number       TEXT    NOT NULL UNIQUE,
  room_type_id INTEGER NOT NULL REFERENCES room_types(id),
  active       INTEGER NOT NULL DEFAULT 1,
  updated_at   TEXT    NOT NULL
);

CREATE TABLE guests (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  phone      TEXT NOT NULL DEFAULT '',
  email      TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);

CREATE TABLE bookings (
  id              INTEGER PRIMARY KEY,
  ref             TEXT    NOT NULL UNIQUE,
  room_id         INTEGER NOT NULL REFERENCES rooms(id),
  guest_id        INTEGER NOT NULL REFERENCES guests(id),
  check_in        TEXT    NOT NULL,
  check_out       TEXT    NOT NULL,
  status          TEXT    NOT NULL CHECK (status IN
                    ('hold','confirmed','checked_in','checked_out','cancelled','no_show')),
  source          TEXT    NOT NULL CHECK (source IN ('desk','online')),
  hold_expires_at TEXT,
  total_kobo      INTEGER NOT NULL CHECK (total_kobo >= 0),
  request_id      TEXT UNIQUE,
  payment_ref     TEXT    NOT NULL DEFAULT '',
  cancel_reason   TEXT    NOT NULL DEFAULT '',
  created_at      TEXT    NOT NULL,
  updated_at      TEXT    NOT NULL,
  CHECK (check_out > check_in)
);
CREATE INDEX bookings_room_dates ON bookings (room_id, check_in, check_out);
CREATE INDEX bookings_dates ON bookings (check_in, check_out);

-- Staff accounts live only on the machine that runs the hotel (not replicated).
CREATE TABLE staff (
  id         INTEGER PRIMARY KEY,
  username   TEXT    NOT NULL UNIQUE,
  pass_hash  TEXT    NOT NULL,
  role       TEXT    NOT NULL DEFAULT 'admin',
  active     INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT    NOT NULL
);

-- Outbox: every change to a replicated table, in commit order. The hotel
-- server ships these to the VPS; the VPS applies each one exactly once.
CREATE TABLE changes (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  entity     TEXT    NOT NULL,
  entity_id  INTEGER NOT NULL,
  op         TEXT    NOT NULL CHECK (op IN ('upsert','delete')),
  data       TEXT    NOT NULL,
  created_at TEXT    NOT NULL
);

CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
