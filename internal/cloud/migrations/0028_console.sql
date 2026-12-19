-- The admin console for a thousand hotels (T88).

-- Figures read from each hotel's own file, kept here so a list is one query
-- and nothing is counted twice. A file is opened again only when it changed
-- (mark). They are a copy: losing them only means counting again.
CREATE TABLE hotel_figures (
  tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id),
  rooms     INTEGER NOT NULL DEFAULT 0,
  bookings  INTEGER NOT NULL DEFAULT 0,  -- made in "month"
  month     TEXT    NOT NULL DEFAULT '', -- when that month began, RFC 3339
  err       TEXT    NOT NULL DEFAULT '',
  mark      TEXT    NOT NULL DEFAULT '',
  read_at   TEXT    NOT NULL
);
CREATE INDEX owners_tenant ON owners (tenant_id, id);
CREATE INDEX tenants_place ON tenants (state, city COLLATE NOCASE);
CREATE INDEX tenants_name ON tenants (name COLLATE NOCASE, id);
CREATE INDEX usage_hotel ON message_usage (tenant_id, day);
CREATE INDEX invoices_status ON billing_invoices (status, id);
CREATE INDEX attempts_status ON billing_attempts (status, updated_at);
CREATE INDEX payments_list ON payments (status, updated_at, id);
CREATE INDEX tasks_open ON support_tasks (closed_at, due, id);

-- More kinds of admin, each with only what their work needs (adminMay in
-- admin_access.go). SQLite can't change a CHECK, so the table is made again.
CREATE TABLE admins_new (
  id         INTEGER PRIMARY KEY,
  email      TEXT    NOT NULL UNIQUE,
  pass_hash  TEXT    NOT NULL,
  created_at TEXT    NOT NULL,
  role       TEXT    NOT NULL DEFAULT 'super' CHECK (role IN ('super','reviewer','support','finance','marketing')),
  totp       BLOB,
  totp_on    INTEGER NOT NULL DEFAULT 0,
  totp_step  INTEGER NOT NULL DEFAULT 0,
  off_at     TEXT    NOT NULL DEFAULT ''   -- switched off: can't sign in
);
INSERT INTO admins_new (id, email, pass_hash, created_at, role, totp, totp_on, totp_step)
  SELECT id, email, pass_hash, created_at, role, totp, totp_on, totp_step FROM admins;
DROP TABLE admins;
ALTER TABLE admins_new RENAME TO admins;

-- Each sign-in, so one can be ended from anywhere.
CREATE TABLE admin_sessions (
  id           INTEGER PRIMARY KEY,
  admin_id     INTEGER NOT NULL,
  ip           TEXT    NOT NULL,
  device       TEXT    NOT NULL,
  created_at   TEXT    NOT NULL,
  seen_at      TEXT    NOT NULL,
  confirmed_at TEXT    NOT NULL,          -- last time they proved it is still them
  ended_at     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX admin_sessions_admin ON admin_sessions (admin_id, ended_at, id);

-- A link to choose a new password: works once, for a short time. Only the
-- hash is kept. Replaces passwords that an admin could read.
CREATE TABLE reset_links (
  id         INTEGER PRIMARY KEY,
  kind       TEXT    NOT NULL CHECK (kind IN ('owner','admin')),
  subject_id INTEGER NOT NULL,            -- owners.id or admins.id
  token_hash TEXT    NOT NULL UNIQUE,
  made_by    TEXT    NOT NULL,
  expires_at TEXT    NOT NULL,
  used_at    TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL
);
