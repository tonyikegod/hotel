-- One reading per room/device/day. Keep historical readings in the original room.
CREATE TABLE room_energy (
 id INTEGER PRIMARY KEY,
 room_id INTEGER NOT NULL REFERENCES rooms(id),
 device_id INTEGER NOT NULL REFERENCES power_devices(id),
 day TEXT NOT NULL,
 kwh REAL NOT NULL DEFAULT 0,
 watts REAL,
 volts REAL,
 amps REAL,
 updated_at TEXT NOT NULL,
 UNIQUE(day, room_id, device_id)
);
CREATE INDEX energy_last ON room_energy(device_id,updated_at);
