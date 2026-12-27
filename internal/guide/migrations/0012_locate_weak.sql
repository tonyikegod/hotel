-- A class for fits with thin proof (T143): the name alone, or several places
-- of the name. They wait in a list of their own, never among the good ones.
-- SQLite can't change a CHECK, so the table is made again with its rows.
CREATE TABLE locate_items_new (
  run_id     INTEGER NOT NULL REFERENCES locate_runs(id),
  hotel_id   INTEGER NOT NULL REFERENCES hotels(id),
  status     TEXT NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','working','done','failed')),
  tries      INTEGER NOT NULL DEFAULT 0,
  asked      TEXT NOT NULL DEFAULT '',
  class      TEXT NOT NULL DEFAULT '' CHECK (class IN ('','high','street','area','unmatched','conflict','weak')),
  lat_e6     INTEGER,
  lng_e6     INTEGER,
  precision  TEXT NOT NULL DEFAULT '',
  score      INTEGER NOT NULL DEFAULT 0,
  evidence   TEXT NOT NULL DEFAULT '',
  others     TEXT NOT NULL DEFAULT '[]',
  error      TEXT NOT NULL DEFAULT '',
  claimed_at TEXT NOT NULL DEFAULT '',
  done_at    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run_id, hotel_id)
) WITHOUT ROWID;
INSERT INTO locate_items_new(run_id,hotel_id,status,tries,asked,class,lat_e6,lng_e6,precision,score,evidence,others,error,claimed_at,done_at)
  SELECT run_id,hotel_id,status,tries,asked,class,lat_e6,lng_e6,precision,score,evidence,others,error,claimed_at,done_at FROM locate_items;
DROP TABLE locate_items;
ALTER TABLE locate_items_new RENAME TO locate_items;
CREATE INDEX locate_items_next ON locate_items (run_id, status);
CREATE INDEX locate_items_done ON locate_items (run_id, done_at) WHERE done_at != '';
