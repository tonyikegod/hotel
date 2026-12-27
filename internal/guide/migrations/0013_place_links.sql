-- Links a hotel opens on a phone at its gate to say where it is (T144). The
-- link shows the hotel's name and town and lets one position be sent. It
-- gives nobody the hotel, and the position waits for a person like any other.
CREATE TABLE place_links (
  id         INTEGER PRIMARY KEY,
  hotel_id   INTEGER NOT NULL REFERENCES hotels(id),
  token_hash TEXT NOT NULL UNIQUE,            -- the link itself is shown once and never kept
  made_by    TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  opened_at  TEXT NOT NULL DEFAULT '',
  used_at    TEXT NOT NULL DEFAULT '',
  ended_at   TEXT NOT NULL DEFAULT ''         -- a newer link took its place
);
CREATE INDEX place_links_hotel ON place_links (hotel_id, id);
