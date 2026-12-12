-- Smart breakers and plugs (Tuya), switched over the hotel network.
-- local_key never leaves the hotel: it is not in the replicated columns.
CREATE TABLE power_devices (
  id          INTEGER PRIMARY KEY,
  name        TEXT    NOT NULL,
  room_id     INTEGER REFERENCES rooms(id),
  device_id   TEXT    NOT NULL UNIQUE,
  local_key   TEXT    NOT NULL DEFAULT '',
  ip          TEXT    NOT NULL DEFAULT '',
  version     TEXT    NOT NULL DEFAULT '3.5',
  switch_dp   TEXT    NOT NULL DEFAULT '1',
  auto        INTEGER NOT NULL DEFAULT 1,       -- on at check-in, off at check-out
  state       TEXT    NOT NULL DEFAULT 'unknown',
  last_error  TEXT    NOT NULL DEFAULT '',
  last_seen   TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL
);
