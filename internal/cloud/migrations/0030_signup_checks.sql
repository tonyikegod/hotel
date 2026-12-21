-- How a new hotel proves who it is (T116): by SMS, by email or by both, as
-- the platform admin chooses. Until it is changed, SMS alone, as before.
CREATE TABLE signup_checks (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  sms        INTEGER NOT NULL DEFAULT 1,
  email      INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT    NOT NULL DEFAULT '',
  updated_by TEXT    NOT NULL DEFAULT ''
);
INSERT INTO signup_checks (id) VALUES (1);

-- A code may now go by email too: the address, its code, and which codes
-- this sign-up must give ("sms", "email" or "sms,email").
ALTER TABLE signups ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE signups ADD COLUMN email_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE signups ADD COLUMN needs TEXT NOT NULL DEFAULT 'sms';
CREATE INDEX signup_email ON signups (email, created_at);

-- When the owner's email was proved. Owners who joined before stay NULL.
ALTER TABLE owners ADD COLUMN email_verified_at TEXT;
