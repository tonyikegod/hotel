-- What a hotel's own computer says is wrong with it (T241): its records can't
-- reach ghms.ng, no recent backup, the disk nearly full. A row goes when the
-- computer says it is well again. told_at is when the owner was told.
CREATE TABLE hotel_troubles (
  tenant_id INTEGER NOT NULL,
  kind      TEXT    NOT NULL,
  since     TEXT    NOT NULL,
  told_at   TEXT    NOT NULL DEFAULT '',
  PRIMARY KEY (tenant_id, kind)
) WITHOUT ROWID;

-- The platform's own warnings that have been sent, so that a restart doesn't
-- send them again and so that we can say when a trouble is over.
CREATE TABLE health_told (
  name    TEXT PRIMARY KEY,
  since   TEXT NOT NULL,
  told_at TEXT NOT NULL,
  fine_at TEXT NOT NULL DEFAULT ''   -- well again since; '' while it lasts
) WITHOUT ROWID;
