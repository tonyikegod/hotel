-- Platform admin console (T03).

-- The platform operator's own accounts, separate from hotel owners.
-- Created with `hms cloud -create-admin EMAIL`.
CREATE TABLE admins (
  id         INTEGER PRIMARY KEY,
  email      TEXT    NOT NULL UNIQUE,
  pass_hash  TEXT    NOT NULL,
  created_at TEXT    NOT NULL
);

-- Every admin action, append-only.
CREATE TABLE admin_audit (
  id          INTEGER PRIMARY KEY,
  admin_id    INTEGER NOT NULL,
  admin_email TEXT    NOT NULL,
  action      TEXT    NOT NULL,
  tenant_id   INTEGER NOT NULL DEFAULT 0,
  details     TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL
);
CREATE INDEX admin_audit_tenant ON admin_audit (tenant_id, id);

-- Suspended hotels take no new online bookings. Everything else keeps
-- working: the hotel PC, sync, the owner dashboard and the staff app.
ALTER TABLE tenants ADD COLUMN suspended INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tenants ADD COLUMN suspended_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE tenants ADD COLUMN suspended_at TEXT NOT NULL DEFAULT '';

-- When the hotel PC last contacted the VPS, saved at most every 10 minutes
-- so it survives a VPS restart. '' = never.
ALTER TABLE tenants ADD COLUMN last_seen_at TEXT NOT NULL DEFAULT '';
