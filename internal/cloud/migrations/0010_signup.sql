CREATE TABLE owners_new (
 id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL REFERENCES tenants(id),
 email TEXT UNIQUE, pass_hash TEXT NOT NULL, created_at TEXT NOT NULL,
 phone TEXT UNIQUE, phone_verified_at TEXT, full_name TEXT NOT NULL DEFAULT '',
 version INTEGER NOT NULL DEFAULT 0
);
INSERT INTO owners_new(id,tenant_id,email,pass_hash,created_at)
 SELECT id,tenant_id,email,pass_hash,created_at FROM owners;
DROP TABLE owners;
ALTER TABLE owners_new RENAME TO owners;
ALTER TABLE tenants ADD COLUMN lat_e6 INTEGER;
ALTER TABLE tenants ADD COLUMN lng_e6 INTEGER;
ALTER TABLE tenants ADD COLUMN address TEXT NOT NULL DEFAULT '';
ALTER TABLE tenants ADD COLUMN area TEXT NOT NULL DEFAULT '';
ALTER TABLE tenants ADD COLUMN state TEXT NOT NULL DEFAULT '';
CREATE TABLE signups(
 id TEXT PRIMARY KEY, phone TEXT NOT NULL, purpose TEXT NOT NULL,
 code_hash TEXT NOT NULL, code_expires_at TEXT NOT NULL, code_tries INTEGER DEFAULT 0,
 sends INTEGER DEFAULT 1, verified_at TEXT, step TEXT NOT NULL DEFAULT 'code',
 data TEXT NOT NULL DEFAULT '{}', ip TEXT NOT NULL, created_at TEXT, updated_at TEXT,
 tenant_id INTEGER REFERENCES tenants(id)
);
CREATE INDEX signup_phone ON signups(phone,created_at);
CREATE TABLE listings(
 tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id),ready INTEGER DEFAULT 0,
 why_not TEXT DEFAULT 'Checking setup',from_price_kobo INTEGER DEFAULT 0, rooms INTEGER DEFAULT 0,
 cover TEXT DEFAULT '',verified INTEGER DEFAULT 0, refreshed_at TEXT DEFAULT '',dirty INTEGER DEFAULT 1
);
INSERT INTO listings(tenant_id) SELECT id FROM tenants;
