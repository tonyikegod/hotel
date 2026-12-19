-- Checking hotels against the web and our own map (T90).

-- Named places read from the map file the server already has: hotels, and the
-- landmarks people give directions by. Read again when the map file changes.
-- © OpenStreetMap contributors, ODbL.
CREATE TABLE map_places (
  id INTEGER PRIMARY KEY, name TEXT NOT NULL, name_key TEXT NOT NULL, kind TEXT NOT NULL,
  hotel INTEGER NOT NULL,            -- 1: a place to stay, 0: a landmark
  lat_e6 INTEGER NOT NULL, lng_e6 INTEGER NOT NULL
);
CREATE INDEX map_places_at ON map_places (hotel, lat_e6, lng_e6);
CREATE TABLE map_read (one INTEGER PRIMARY KEY CHECK (one=1), version TEXT NOT NULL, places INTEGER NOT NULL, at TEXT NOT NULL);

-- One look at the web for one hotel. What it found is a proposal: phones,
-- emails and positions wait in their own lists until a person approves each.
CREATE TABLE checks (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  status   TEXT NOT NULL CHECK (status IN ('queued','running','done','failed')),
  verdict  TEXT NOT NULL DEFAULT '' CHECK (verdict IN ('','agrees','differs','closed','not_found')),
  score    INTEGER NOT NULL DEFAULT 0,  -- how much of our record other sites agree with, 0 to 100
  found    TEXT NOT NULL DEFAULT '{}',  -- what was found, with the page each thing is from
  note     TEXT NOT NULL DEFAULT '',
  tries    INTEGER NOT NULL DEFAULT 0,
  searches INTEGER NOT NULL DEFAULT 0,
  cost_micro INTEGER NOT NULL DEFAULT 0, -- millionths of a US dollar, worked out from the public prices
  asked_by TEXT NOT NULL, created_at TEXT NOT NULL, started_at TEXT NOT NULL DEFAULT '', done_at TEXT NOT NULL DEFAULT '',
  seen_by  TEXT NOT NULL DEFAULT '', seen_at TEXT NOT NULL DEFAULT '' -- a person has dealt with it
);
CREATE UNIQUE INDEX checks_once ON checks (hotel_id) WHERE status IN ('queued','running');
CREATE INDEX checks_hotel ON checks (hotel_id, id);
CREATE INDEX checks_list ON checks (status, verdict, id);
CREATE INDEX checks_day ON checks (started_at) WHERE started_at!='';
