-- Who is dealing with a guest's request, and which can't wait (T193).
--
-- taken_by is the person's name as the hotel sees it, never shown to the
-- guest; '' is nobody. urgent is the hotel's own mark: it moves the request
-- up their list and changes no deadline or promise.
ALTER TABLE guest_help ADD COLUMN taken_by TEXT    NOT NULL DEFAULT '';
ALTER TABLE guest_help ADD COLUMN urgent   INTEGER NOT NULL DEFAULT 0;

-- The log may now also say who took a request, gave it back or marked it.
-- SQLite can't widen a CHECK, so the table is made again with every line.
CREATE TABLE guest_help_log_new (
  id         INTEGER PRIMARY KEY,
  help_id    INTEGER NOT NULL REFERENCES guest_help(id),
  who        TEXT    NOT NULL CHECK (who IN ('guest','hotel','ghms')),
  did        TEXT    NOT NULL CHECK (did IN ('asked','wrote','note','looking','resolved','solved','ghms_asked','took','gave_back','urgent','not_urgent')),
  by_name    TEXT    NOT NULL DEFAULT '',
  words      TEXT    NOT NULL DEFAULT '',
  private    INTEGER NOT NULL DEFAULT 0,
  once       TEXT    NOT NULL,
  created_at TEXT    NOT NULL,
  UNIQUE (help_id, once)
);
INSERT INTO guest_help_log_new(id,help_id,who,did,by_name,words,private,once,created_at)
  SELECT id,help_id,who,did,by_name,words,private,once,created_at FROM guest_help_log;
DROP TABLE guest_help_log;
ALTER TABLE guest_help_log_new RENAME TO guest_help_log;
