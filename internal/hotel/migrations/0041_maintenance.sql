-- Maintenance requests (T19).
-- Numbered 0041 in Agent A's working range; renamed to the next free number
-- before merge.
--
-- A fault in a room or somewhere else (the kitchen, the generator...). It
-- moves open -> assigned -> in_progress -> done, or is cancelled. If it put
-- its room out of order, the room comes back (as dirty, to be cleaned after
-- the work) when the request is done or cancelled.
CREATE TABLE maintenance_requests (
  id            INTEGER PRIMARY KEY,
  room_id       INTEGER REFERENCES rooms(id),     -- NULL: somewhere else, see area
  area          TEXT    NOT NULL DEFAULT '',
  title         TEXT    NOT NULL,
  details       TEXT    NOT NULL DEFAULT '',
  priority      TEXT    NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
  status        TEXT    NOT NULL DEFAULT 'open'
                CHECK (status IN ('open', 'assigned', 'in_progress', 'done', 'cancelled')),
  out_of_order  INTEGER NOT NULL DEFAULT 0,       -- this request keeps its room out of order
  reported_by   TEXT    NOT NULL DEFAULT '',
  -- Who is fixing it: a member of staff (staff_id) or someone from outside
  -- (staff_id 0, a name such as "Musa the plumber"). No foreign key: staff
  -- logins are not copied to the VPS.
  assigned_staff_id INTEGER NOT NULL DEFAULT 0,
  assigned_to   TEXT    NOT NULL DEFAULT '',
  assigned_at   TEXT    NOT NULL DEFAULT '',
  started_at    TEXT    NOT NULL DEFAULT '',
  done_at       TEXT    NOT NULL DEFAULT '',
  done_by       TEXT    NOT NULL DEFAULT '',
  resolution    TEXT    NOT NULL DEFAULT '',      -- what was done, or why it was cancelled
  cost_kobo     INTEGER NOT NULL DEFAULT 0 CHECK (cost_kobo >= 0),
  created_at    TEXT    NOT NULL,
  updated_at    TEXT    NOT NULL
);
CREATE INDEX maintenance_status ON maintenance_requests (status, id);
CREATE INDEX maintenance_room ON maintenance_requests (room_id, status);
