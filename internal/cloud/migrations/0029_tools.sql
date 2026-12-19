-- Tools for running the platform (T90).

-- The hotel checker's key, sealed like the other providers' keys, and its limits.
CREATE TABLE ai_settings (
  one        INTEGER PRIMARY KEY CHECK (one=1),
  sealed     BLOB,                          -- never returned by any API
  running    INTEGER NOT NULL DEFAULT 0,
  daily      INTEGER NOT NULL DEFAULT 50,   -- hotels a day at most
  problem    TEXT    NOT NULL DEFAULT '',
  updated_at TEXT    NOT NULL
);

-- What we know of a hotel and want to remember. Only admins see it.
CREATE TABLE admin_notes (
  id         INTEGER PRIMARY KEY,
  kind       TEXT    NOT NULL CHECK (kind IN ('hotel','record')), -- a registered hotel, or a directory record
  ref        INTEGER NOT NULL,
  name       TEXT    NOT NULL,              -- the hotel's name when it was written
  label      TEXT    NOT NULL DEFAULT '',
  note       TEXT    NOT NULL DEFAULT '',
  who        TEXT    NOT NULL,
  created_at TEXT    NOT NULL,
  removed_by TEXT    NOT NULL DEFAULT '',
  removed_at TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX admin_notes_of ON admin_notes (kind, ref, id);
CREATE INDEX admin_notes_label ON admin_notes (label, id) WHERE removed_at='';

-- A list with its filters, kept under a name by one admin.
CREATE TABLE saved_views (
  id INTEGER PRIMARY KEY, admin_id INTEGER NOT NULL, name TEXT NOT NULL, route TEXT NOT NULL, created_at TEXT NOT NULL,
  UNIQUE (admin_id, name)
);

-- News from ghms.ng on the owners' dashboard. Nothing is sent to a phone.
CREATE TABLE platform_notices (
  id INTEGER PRIMARY KEY, title TEXT NOT NULL, body TEXT NOT NULL,
  audience TEXT NOT NULL CHECK (audience IN ('all','trial','unpaid','edge','cloud')),
  from_day TEXT NOT NULL, to_day TEXT NOT NULL,
  created_by TEXT NOT NULL, created_at TEXT NOT NULL,
  ended_by TEXT NOT NULL DEFAULT '', ended_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX platform_notices_now ON platform_notices (to_day, from_day);
