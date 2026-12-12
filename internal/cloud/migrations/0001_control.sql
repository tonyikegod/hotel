-- Control database on the VPS: who the hotels are and how they connect.
-- Each hotel's own data lives in its own file: tenants/<id>.db

CREATE TABLE tenants (
  id              INTEGER PRIMARY KEY,
  slug            TEXT    NOT NULL UNIQUE,
  name            TEXT    NOT NULL,
  phone           TEXT    NOT NULL DEFAULT '',
  city            TEXT    NOT NULL DEFAULT '',
  -- edge:  the hotel's own server decides bookings (works offline)
  -- cloud: the VPS copy is the main database (no hotel server)
  mode            TEXT    NOT NULL CHECK (mode IN ('edge', 'cloud')),
  booking_enabled INTEGER NOT NULL DEFAULT 1,
  created_at      TEXT    NOT NULL
);

CREATE TABLE owners (
  id         INTEGER PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  email      TEXT    NOT NULL UNIQUE,
  pass_hash  TEXT    NOT NULL,
  created_at TEXT    NOT NULL
);

-- One active hotel server per hotel. Pairing a new one revokes the old one,
-- so two machines can never both sell the same rooms.
CREATE TABLE edge_devices (
  id         INTEGER PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  token_hash TEXT    NOT NULL UNIQUE,
  label      TEXT    NOT NULL DEFAULT '',
  revoked    INTEGER NOT NULL DEFAULT 0,
  created_at TEXT    NOT NULL
);
CREATE INDEX edge_devices_tenant ON edge_devices (tenant_id);

CREATE TABLE pairing_codes (
  code_hash  TEXT    PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  expires_at TEXT    NOT NULL,
  used       INTEGER NOT NULL DEFAULT 0
);
