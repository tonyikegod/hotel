-- What the admin sets for search engines and adverts (T80). One row. Every
-- value is checked before it is kept: IDs and words, never code.
CREATE TABLE site_settings (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  settings   TEXT NOT NULL DEFAULT '{}',
  picture    BLOB,
  updated_at TEXT NOT NULL DEFAULT ''
);
INSERT INTO site_settings (id) VALUES (1);
