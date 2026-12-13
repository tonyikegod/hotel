-- Roles and permissions (T15). Numbered 0050 in Claude's working range;
-- renamed to the next free number before merge.
--
-- A role is a set of permissions. The six built-in roles get theirs from the
-- code (hotel.Permissions); only a hotel's changes are stored here, as
-- space-separated permission keys, so permissions added by later releases
-- reach the right roles. Hotel-made roles are based on a built-in one.
-- Like staff, roles stay at the hotel: they are not copied to the VPS.
CREATE TABLE roles (
  id           INTEGER PRIMARY KEY,
  code         TEXT    NOT NULL UNIQUE,
  name         TEXT    NOT NULL,
  base         TEXT    NOT NULL,
  perms_add    TEXT    NOT NULL DEFAULT '',
  perms_remove TEXT    NOT NULL DEFAULT '',
  builtin      INTEGER NOT NULL DEFAULT 0,
  updated_at   TEXT    NOT NULL
);
INSERT INTO roles (code, name, base, builtin, updated_at) VALUES
  ('admin',        'Admin',            'admin',        1, '2026-12-13T00:00:00Z'),
  ('frontdesk',    'Front desk',       'frontdesk',    1, '2026-12-13T00:00:00Z'),
  ('housekeeping', 'Housekeeping',     'housekeeping', 1, '2026-12-13T00:00:00Z'),
  ('pos',          'Bar & restaurant', 'pos',          1, '2026-12-13T00:00:00Z'),
  ('kitchen',      'Kitchen',          'kitchen',      1, '2026-12-13T00:00:00Z'),
  ('store',        'Store',            'store',        1, '2026-12-13T00:00:00Z');

-- One person's permissions on top of, or taken from, their role's.
ALTER TABLE staff ADD COLUMN perms_add TEXT NOT NULL DEFAULT '';
ALTER TABLE staff ADD COLUMN perms_remove TEXT NOT NULL DEFAULT '';

-- Supervisor PIN for approving voids and discounts over the hotel's limit.
-- A secret like the password hash: never copied to the VPS, returned or logged.
ALTER TABLE staff ADD COLUMN pin_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE staff ADD COLUMN pin_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE staff ADD COLUMN pin_locked_until TEXT NOT NULL DEFAULT '';
