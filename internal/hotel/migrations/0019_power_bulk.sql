-- Device types, what switches off at check-out, and daily schedules (T32).

-- ac, lights, socket or other. Guessed for existing devices from the name.
ALTER TABLE power_devices ADD COLUMN kind TEXT NOT NULL DEFAULT 'other';
UPDATE power_devices SET kind = CASE
  WHEN lower(name) LIKE '% ac%' OR lower(name) LIKE 'ac %' OR lower(name) LIKE '%air con%' OR lower(name) LIKE '%aircon%' THEN 'ac'
  WHEN lower(name) LIKE '%light%' OR lower(name) LIKE '%lamp%' OR lower(name) LIKE '%bulb%' THEN 'lights'
  WHEN lower(name) LIKE '%socket%' OR lower(name) LIKE '%plug%' THEN 'socket'
  ELSE 'other' END;

-- Which device types switch off when a guest checks out (comma-separated).
-- All of them by default, as before.
CREATE TABLE power_settings (
  id           INTEGER PRIMARY KEY CHECK (id = 1),
  checkout_off TEXT    NOT NULL DEFAULT 'ac,lights,socket,other',
  updated_at   TEXT    NOT NULL DEFAULT ''
);
INSERT INTO power_settings (id) VALUES (1);

-- Daily schedules in hotel time, e.g. corridor lights on 18:00, off 06:00.
CREATE TABLE power_schedules (
  id         INTEGER PRIMARY KEY,
  device_id  INTEGER NOT NULL REFERENCES power_devices(id),
  on_at      TEXT    NOT NULL, -- HH:MM
  off_at     TEXT    NOT NULL, -- HH:MM
  enabled    INTEGER NOT NULL DEFAULT 1,
  last_fired TEXT    NOT NULL DEFAULT '', -- the switch time last acted on (RFC 3339 UTC)
  updated_at TEXT    NOT NULL
);
