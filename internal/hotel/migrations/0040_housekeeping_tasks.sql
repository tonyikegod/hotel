-- Housekeeping tasks, inspection and supplies (T18).
-- Numbered 0040 in Agent A's working range; renamed to the next free number
-- before merge.

-- One cleaning job per room per hotel day: who cleans it, and how far it
-- got. It moves to_clean -> cleaning -> done -> inspected; an inspection can
-- send it back to to_clean. The room's own hk_status follows along (dirty,
-- cleaning, clean, inspected), so the room board keeps working.
CREATE TABLE hk_tasks (
  id           INTEGER PRIMARY KEY,
  date         TEXT    NOT NULL,                 -- hotel day, YYYY-MM-DD
  room_id      INTEGER NOT NULL REFERENCES rooms(id),
  -- No foreign key: staff logins are not copied to the VPS.
  staff_id     INTEGER NOT NULL DEFAULT 0,       -- 0: not assigned yet
  staff_name   TEXT    NOT NULL DEFAULT '',
  status       TEXT    NOT NULL DEFAULT 'to_clean'
               CHECK (status IN ('to_clean', 'cleaning', 'done', 'inspected')),
  assigned_by  TEXT    NOT NULL DEFAULT '',
  started_at   TEXT    NOT NULL DEFAULT '',
  done_at      TEXT    NOT NULL DEFAULT '',
  note         TEXT    NOT NULL DEFAULT '',      -- the housekeeper's note
  inspected_at TEXT    NOT NULL DEFAULT '',
  inspected_by TEXT    NOT NULL DEFAULT '',
  inspect_note TEXT    NOT NULL DEFAULT '',      -- why it was sent back, or a remark
  sent_back    INTEGER NOT NULL DEFAULT 0,       -- times an inspection sent it back
  created_at   TEXT    NOT NULL,
  updated_at   TEXT    NOT NULL
);
CREATE UNIQUE INDEX hk_tasks_day_room ON hk_tasks (date, room_id);
CREATE INDEX hk_tasks_staff ON hk_tasks (staff_id, date);

-- What a clean room of each type should get (2 soaps, 1 toilet roll...).
CREATE TABLE amenity_standards (
  id            INTEGER PRIMARY KEY,
  room_type_id  INTEGER NOT NULL REFERENCES room_types(id),
  stock_item_id INTEGER NOT NULL REFERENCES stock_items(id),
  qty           REAL    NOT NULL CHECK (qty > 0),
  updated_at    TEXT    NOT NULL,
  UNIQUE (room_type_id, stock_item_id)
);

-- Supplies a housekeeper actually put in a room. Each row also took the
-- quantity out of stock (a stock move of kind 'issue', ref HK-<task id>).
-- The unit cost is kept as it was that day, so the supply report doesn't
-- change when prices do.
CREATE TABLE hk_supplies (
  id             INTEGER PRIMARY KEY,
  task_id        INTEGER NOT NULL REFERENCES hk_tasks(id),
  room_id        INTEGER NOT NULL REFERENCES rooms(id),
  staff_id       INTEGER NOT NULL DEFAULT 0,
  staff_name     TEXT    NOT NULL DEFAULT '',
  stock_item_id  INTEGER NOT NULL REFERENCES stock_items(id),
  qty            REAL    NOT NULL CHECK (qty > 0),
  unit_cost_kobo INTEGER NOT NULL DEFAULT 0,
  created_at     TEXT    NOT NULL
);
CREATE INDEX hk_supplies_task ON hk_supplies (task_id);
