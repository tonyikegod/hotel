-- The public booking page's own content (T26), edited in the owner
-- dashboard and kept on the VPS only: hotels with their own PC don't need it
-- offline, and the VPS never writes into an edge hotel's copy.
CREATE TABLE public_pages (
  tenant_id   INTEGER PRIMARY KEY REFERENCES tenants(id),
  description TEXT    NOT NULL DEFAULT '',
  amenities   TEXT    NOT NULL DEFAULT '',   -- one per line
  policies    TEXT    NOT NULL DEFAULT '',
  map_url     TEXT    NOT NULL DEFAULT '',
  whatsapp    TEXT    NOT NULL DEFAULT '',   -- digits, with the country code (234…)
  updated_at  TEXT    NOT NULL DEFAULT ''
);

-- Photos: the files are data/media/<tenant>/<file>-1600.jpg and -400.jpg.
CREATE TABLE photos (
  id           INTEGER PRIMARY KEY,
  tenant_id    INTEGER NOT NULL REFERENCES tenants(id),
  kind         TEXT    NOT NULL CHECK (kind IN ('cover', 'room')),
  room_type_id INTEGER NOT NULL DEFAULT 0,
  file         TEXT    NOT NULL UNIQUE,
  width        INTEGER NOT NULL,
  height       INTEGER NOT NULL,
  bytes        INTEGER NOT NULL,             -- both sizes together, for the limit per hotel
  created_at   TEXT    NOT NULL
);
CREATE INDEX photos_tenant ON photos (tenant_id, kind, room_type_id, id);
