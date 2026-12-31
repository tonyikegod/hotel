-- What guests ask before they book (T194). A hotel answers a fixed list of
-- questions, each with the day it last said so. No row means nobody has
-- answered, which is never shown as "no". rev goes up with every change.
CREATE TABLE hotel_facts (
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  code       TEXT    NOT NULL,
  answer     TEXT    NOT NULL CHECK (answer IN ('yes','paid','no')), -- paid: yes, for extra money
  note       TEXT    NOT NULL DEFAULT '',
  checked_at TEXT    NOT NULL,
  rev        INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (tenant_id, code)
) WITHOUT ROWID;

-- Other questions, written and answered by the hotel itself.
CREATE TABLE hotel_questions (
  id         INTEGER PRIMARY KEY,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  question   TEXT    NOT NULL,
  answer     TEXT    NOT NULL,
  updated_at TEXT    NOT NULL
);
CREATE INDEX hotel_questions_hotel ON hotel_questions (tenant_id, id);
