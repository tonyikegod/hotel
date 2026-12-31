-- A checked position is checked for an address (T220). When a record's
-- street or state changes afterwards, the position is marked: it is no longer
-- exact anywhere until a person looks again. It is not deleted, and records
-- changed before this are not marked: nobody knows what they said.
ALTER TABLE hotels ADD COLUMN pin_stale INTEGER NOT NULL DEFAULT 0;
CREATE TRIGGER hotels_pin_stale AFTER UPDATE OF address, state ON hotels
 WHEN old.lat_e6 IS NOT NULL AND new.lat_e6 IS NOT NULL AND new.pin_stale=0 AND (new.state!=old.state OR
  replace(replace(replace(replace(lower(new.address),',',''),'.',''),' ',''),'-','')!=replace(replace(replace(replace(lower(old.address),',',''),'.',''),' ',''),'-',''))
BEGIN UPDATE hotels SET pin_stale=1 WHERE id=new.id; END;

-- The audit of exact positions: are at least 99 in 100 on the right building?
-- The whole sample is drawn and written down before anybody looks, by a seed
-- the server picks. Nothing about it can be changed afterwards: a line can be
-- answered, and an audit can be finished or given up, with the reason.
CREATE TABLE map_audits (
  id INTEGER PRIMARY KEY,
  seed INTEGER NOT NULL,
  rules INTEGER NOT NULL,              -- auditRules when it was drawn
  population INTEGER NOT NULL,         -- exact positions it was drawn from
  left_out INTEGER NOT NULL,           -- hotels kept out of it: the pilot's, earlier audits'
  size INTEGER NOT NULL,
  cohort TEXT NOT NULL,                -- fingerprint of the positions it was drawn from
  purpose TEXT NOT NULL,               -- why, and how reviewers are chosen, written before
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','finished','given_up')),
  statement TEXT NOT NULL DEFAULT '',  -- who the reviewers were, or why it was given up
  result TEXT NOT NULL DEFAULT '',     -- JSON, worked out once when it is finished
  created_by TEXT NOT NULL, created_at TEXT NOT NULL,
  ended_by TEXT NOT NULL DEFAULT '', ended_at TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX map_audits_open ON map_audits (status) WHERE status='open';

CREATE TABLE map_audit_items (
  id INTEGER PRIMARY KEY,
  audit_id INTEGER NOT NULL REFERENCES map_audits(id),
  n INTEGER NOT NULL,                  -- its place in the draw
  hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  pin_id INTEGER NOT NULL REFERENCES pins(id),
  lat_e6 INTEGER NOT NULL, lng_e6 INTEGER NOT NULL,
  name TEXT NOT NULL, address TEXT NOT NULL, city TEXT NOT NULL, state TEXT NOT NULL,
  source TEXT NOT NULL, approved_by TEXT NOT NULL, approved_at TEXT NOT NULL,
  answer TEXT NOT NULL DEFAULT '' CHECK (answer IN ('','right','wrong','unclear')),
  UNIQUE (audit_id, hotel_id), UNIQUE (audit_id, n)
);

-- One look by one person.
CREATE TABLE map_audit_looks (
  item_id INTEGER NOT NULL REFERENCES map_audit_items(id),
  who TEXT NOT NULL,
  verdict TEXT NOT NULL,               -- AuditVerdicts
  proof TEXT NOT NULL,                 -- AuditProofs
  note TEXT NOT NULL,
  lat_e6 INTEGER, lng_e6 INTEGER,      -- where the person found the hotel, if they did
  created_at TEXT NOT NULL,
  PRIMARY KEY (item_id, who)
);
-- Who is looking at which line now. passed: this person won't do this one.
CREATE TABLE map_audit_desk (
  item_id INTEGER NOT NULL REFERENCES map_audit_items(id),
  who TEXT NOT NULL,
  until TEXT NOT NULL,
  passed TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (item_id, who)
);
CREATE INDEX map_audit_desk_who ON map_audit_desk (who, until);

CREATE TRIGGER map_audits_keep BEFORE UPDATE ON map_audits WHEN old.status!='open' OR new.seed!=old.seed OR new.rules!=old.rules OR new.population!=old.population
 OR new.left_out!=old.left_out OR new.size!=old.size OR new.cohort!=old.cohort OR new.purpose!=old.purpose OR new.created_by!=old.created_by OR new.created_at!=old.created_at
BEGIN SELECT RAISE(ABORT, 'an audit cannot be changed'); END;
CREATE TRIGGER map_audits_stay BEFORE DELETE ON map_audits BEGIN SELECT RAISE(ABORT, 'an audit cannot be deleted'); END;
CREATE TRIGGER map_audit_items_keep BEFORE UPDATE ON map_audit_items WHEN old.answer!='' OR new.audit_id!=old.audit_id OR new.n!=old.n OR new.hotel_id!=old.hotel_id
 OR new.pin_id!=old.pin_id OR new.lat_e6!=old.lat_e6 OR new.lng_e6!=old.lng_e6 OR new.name!=old.name OR new.address!=old.address OR new.city!=old.city
 OR new.state!=old.state OR new.approved_by!=old.approved_by OR new.approved_at!=old.approved_at
BEGIN SELECT RAISE(ABORT, 'an audit cannot be changed'); END;
CREATE TRIGGER map_audit_items_stay BEFORE DELETE ON map_audit_items BEGIN SELECT RAISE(ABORT, 'an audit cannot be changed'); END;
CREATE TRIGGER map_audit_items_full BEFORE INSERT ON map_audit_items
 WHEN (SELECT status!='open' OR size<=(SELECT count(*) FROM map_audit_items i WHERE i.audit_id=a.id) FROM map_audits a WHERE a.id=new.audit_id)
BEGIN SELECT RAISE(ABORT, 'an audit cannot be changed'); END;
CREATE TRIGGER map_audit_looks_keep BEFORE UPDATE ON map_audit_looks BEGIN SELECT RAISE(ABORT, 'an answer cannot be changed'); END;
CREATE TRIGGER map_audit_looks_stay BEFORE DELETE ON map_audit_looks BEGIN SELECT RAISE(ABORT, 'an answer cannot be changed'); END;
