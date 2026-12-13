-- Power incidents, cleaning allowance and device health (T31).

-- Device health: a device that fails 3 checks in a row is unreachable.
ALTER TABLE power_devices ADD COLUMN fail_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE power_devices ADD COLUMN health TEXT NOT NULL DEFAULT 'ok'; -- ok, unreachable
-- Set when staff resolve a tamper incident while the power is still on: no
-- new tamper incident for this device until its power has been seen off.
ALTER TABLE power_devices ADD COLUMN tamper_ack INTEGER NOT NULL DEFAULT 0;

-- An incident is opened once, alerted once, and resolved once. At most one
-- open incident per device and kind (the partial unique index), so finding
-- the same problem again changes nothing.
CREATE TABLE power_incidents (
  id          INTEGER PRIMARY KEY,
  kind        TEXT    NOT NULL CHECK (kind IN ('tamper', 'unreachable')),
  device_id   INTEGER NOT NULL REFERENCES power_devices(id),
  room_id     INTEGER REFERENCES rooms(id),
  details     TEXT    NOT NULL DEFAULT '',
  opened_at   TEXT    NOT NULL,
  resolved_at TEXT    NOT NULL DEFAULT '',
  resolved_by TEXT    NOT NULL DEFAULT '', -- why: power off, guest checked in, device answered, or a staff name
  note        TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL
);
CREATE UNIQUE INDEX power_incidents_open ON power_incidents (device_id, kind) WHERE resolved_at = '';
CREATE INDEX power_incidents_opened ON power_incidents (opened_at);

-- Cleaning allowance: housekeeping switches an empty room's power on for a
-- while (30 minutes); it then goes off by itself.
CREATE TABLE power_allowances (
  id         INTEGER PRIMARY KEY,
  room_id    INTEGER NOT NULL REFERENCES rooms(id),
  started_at TEXT    NOT NULL,
  ends_at    TEXT    NOT NULL,
  started_by TEXT    NOT NULL,
  ended_at   TEXT    NOT NULL DEFAULT '',
  updated_at TEXT    NOT NULL
);
CREATE INDEX power_allowances_room ON power_allowances (room_id, ended_at);
