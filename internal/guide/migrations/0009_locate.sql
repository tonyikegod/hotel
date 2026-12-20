-- Finding hotels' positions on our own copy of OpenStreetMap, many at a time
-- (T109). What it finds is only ever a candidate in pins: a person approves
-- each one, as before.

-- How sure the finder was: high, street, area or conflict. '' for positions
-- added by a person or the web check.
ALTER TABLE pins ADD COLUMN class TEXT NOT NULL DEFAULT '';
-- The run that added it, so a run can be taken back; 0 for anything else.
ALTER TABLE pins ADD COLUMN run_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pins ADD COLUMN score INTEGER NOT NULL DEFAULT 0;
CREATE INDEX pins_run ON pins (run_id) WHERE run_id > 0;
CREATE INDEX pins_class ON pins (class, status) WHERE class != '';

-- One pass over a list of hotels. It only proposes when it is applied.
CREATE TABLE locate_runs (
  id          INTEGER PRIMARY KEY,
  label       TEXT NOT NULL,                -- which hotels: "Pilot: Delta, FCT, Lagos, Rivers"
  map         TEXT NOT NULL DEFAULT '',     -- the index file it used
  status      TEXT NOT NULL CHECK (status IN ('waiting','working','paused','done','applied','undone')),
  workers     INTEGER NOT NULL DEFAULT 2,
  from_file   TEXT NOT NULL DEFAULT '',     -- results brought from the other server
  backup      TEXT NOT NULL DEFAULT '',     -- the copy of the directory made before it was applied
  note        TEXT NOT NULL DEFAULT '',
  asked_by    TEXT NOT NULL,
  created_at  TEXT NOT NULL,
  started_at  TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT '',
  applied_by  TEXT NOT NULL DEFAULT '', applied_at TEXT NOT NULL DEFAULT '',
  undone_by   TEXT NOT NULL DEFAULT '', undone_at  TEXT NOT NULL DEFAULT ''
);

-- Each hotel of a run: the line the workers take from, and what they found.
CREATE TABLE locate_items (
  run_id     INTEGER NOT NULL REFERENCES locate_runs(id),
  hotel_id   INTEGER NOT NULL REFERENCES hotels(id),
  status     TEXT NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','working','done','failed')),
  tries      INTEGER NOT NULL DEFAULT 0,
  asked      TEXT NOT NULL DEFAULT '',      -- a fingerprint of the name and address that were looked for
  class      TEXT NOT NULL DEFAULT '' CHECK (class IN ('','high','street','area','unmatched','conflict')),
  lat_e6     INTEGER,
  lng_e6     INTEGER,
  precision  TEXT NOT NULL DEFAULT '',
  score      INTEGER NOT NULL DEFAULT 0,
  evidence   TEXT NOT NULL DEFAULT '',
  others     TEXT NOT NULL DEFAULT '[]',    -- the other positions of a conflict
  error      TEXT NOT NULL DEFAULT '',
  claimed_at TEXT NOT NULL DEFAULT '',
  done_at    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run_id, hotel_id)
) WITHOUT ROWID;
CREATE INDEX locate_items_next ON locate_items (run_id, status);
CREATE INDEX locate_items_done ON locate_items (run_id, done_at) WHERE done_at != '';
