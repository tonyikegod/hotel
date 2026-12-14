-- A hotel's announcements on its own booking page (T66): news, offers and
-- notices the owner posts, shown between optional dates (hotel time).
CREATE TABLE announcements (
  id         INTEGER PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  title      TEXT    NOT NULL,
  body       TEXT    NOT NULL DEFAULT '',
  show_from  TEXT    NOT NULL DEFAULT '', -- YYYY-MM-DD, or '' for now
  show_until TEXT    NOT NULL DEFAULT '', -- YYYY-MM-DD (shown that day too), or '' for no end
  created_at TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX announcements_tenant ON announcements (tenant_id, id);
