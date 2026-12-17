-- The hotel guide (T77): hotels we know of that have NOT signed up. It is a
-- separate database file from control.db, so nothing here can take a booking
-- or a payment, and a long import never holds up either.
CREATE TABLE meta (k TEXT PRIMARY KEY, v INTEGER NOT NULL);
INSERT INTO meta VALUES ('rev', 1); -- goes up with every change the public could see
-- How far search engines have been told of changed pages (IndexNow).
CREATE TABLE told (one INTEGER PRIMARY KEY CHECK (one=1), at TEXT NOT NULL, hotel_id INTEGER NOT NULL);

CREATE TABLE imports (
  id          INTEGER PRIMARY KEY,
  kind        TEXT NOT NULL CHECK (kind IN ('hotels','contacts','images')),
  file        TEXT NOT NULL,                 -- a file name in the inbox, never a path
  sha256      TEXT NOT NULL DEFAULT '',
  dry         INTEGER NOT NULL DEFAULT 0,
  status      TEXT NOT NULL CHECK (status IN ('queued','running','done','failed')),
  position    INTEGER NOT NULL DEFAULT 0,    -- records finished: an interrupted import goes on from here
  added       INTEGER NOT NULL DEFAULT 0,
  changed     INTEGER NOT NULL DEFAULT 0,
  same        INTEGER NOT NULL DEFAULT 0,
  skipped     INTEGER NOT NULL DEFAULT 0,
  note        TEXT NOT NULL DEFAULT '',
  asked_by    TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  started_at  TEXT NOT NULL DEFAULT '',
  beat_at     TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX imports_one_running ON imports (status) WHERE status = 'running';
CREATE TABLE import_problems (
  id INTEGER PRIMARY KEY, import_id INTEGER NOT NULL REFERENCES imports(id),
  source_id TEXT NOT NULL, problem TEXT NOT NULL
);
CREATE INDEX import_problems_import ON import_problems (import_id, id);

CREATE TABLE hotels (
  id            INTEGER PRIMARY KEY,
  source        TEXT NOT NULL,               -- "hotels.ng"
  source_id     TEXT NOT NULL,
  source_url    TEXT NOT NULL DEFAULT '',
  source_state  TEXT NOT NULL DEFAULT '',    -- as the source wrote it, e.g. "Lagos12"
  reuse         TEXT NOT NULL DEFAULT 'unknown', -- what we may do with the source's text and photos
  name          TEXT NOT NULL,
  name_key      TEXT NOT NULL,
  find_key      TEXT NOT NULL DEFAULT '',    -- what search looks in; kept by the triggers below
  state         TEXT NOT NULL DEFAULT '',    -- one of the 36 states or FCT; '' is for review
  city          TEXT NOT NULL DEFAULT '',
  lga           TEXT NOT NULL DEFAULT '',
  address       TEXT NOT NULL DEFAULT '',
  address_ok    INTEGER NOT NULL DEFAULT 0,  -- says a street, not only a town
  property_type TEXT NOT NULL DEFAULT '',
  amenities     TEXT NOT NULL DEFAULT '[]',
  lifecycle     TEXT NOT NULL DEFAULT 'draft' CHECK (lifecycle IN ('draft','reviewed','published','archived')),
  claim_state   TEXT NOT NULL DEFAULT 'unclaimed' CHECK (claim_state IN ('unclaimed','pending','approved','suspended')),
  tenant_id     INTEGER UNIQUE,              -- the registered hotel, after an approved claim
  phone         TEXT NOT NULL DEFAULT '',    -- approved by a reviewer; +234…
  email         TEXT NOT NULL DEFAULT '',
  lat_e6        INTEGER,                     -- approved by a reviewer, WGS84
  lng_e6        INTEGER,
  pin_precision TEXT NOT NULL DEFAULT '',
  cover         TEXT NOT NULL DEFAULT '',    -- first approved photo
  room_names    TEXT NOT NULL DEFAULT '',    -- kinds of room the source listed, for a glance
  -- How little we can show: 0 has a photo, rooms, phone, street and pin. The
  -- fullest hotels come first in every list. Kept by the triggers below.
  thin          INTEGER NOT NULL DEFAULT 15,
  locked        INTEGER NOT NULL DEFAULT 0,  -- edited or reviewed here: an import never overwrites it
  source_hash   TEXT NOT NULL,
  import_id     INTEGER NOT NULL,
  created_at    TEXT NOT NULL,
  updated_at    TEXT NOT NULL,
  UNIQUE (source, source_id)
);
CREATE INDEX hotels_az    ON hotels (thin, name_key, id) WHERE lifecycle = 'published' AND tenant_id IS NULL;
CREATE INDEX hotels_state ON hotels (state, thin, name_key, id) WHERE lifecycle = 'published' AND tenant_id IS NULL;
CREATE INDEX hotels_city  ON hotels (state, city COLLATE NOCASE, thin, name_key, id) WHERE lifecycle = 'published' AND tenant_id IS NULL;
CREATE INDEX hotels_pin   ON hotels (lat_e6, lng_e6) WHERE lifecycle = 'published' AND tenant_id IS NULL AND lat_e6 IS NOT NULL;
CREATE INDEX hotels_work  ON hotels (lifecycle, state, id);
CREATE INDEX hotels_changed ON hotels (updated_at, id) WHERE lifecycle = 'published' AND tenant_id IS NULL;
CREATE INDEX hotels_key   ON hotels (name_key, state);
-- Full-text search: finds the hotels for a few letters of each word without
-- reading through the list.
CREATE VIRTUAL TABLE hotels_words USING fts5(words, prefix='2 3 4', tokenize='unicode61 remove_diacritics 2');
CREATE TRIGGER hotels_new AFTER INSERT ON hotels BEGIN
 UPDATE hotels SET find_key=new.name_key||' '||lower(new.city||' '||new.address),
  thin=15-8*(new.cover!='')-4*(new.room_names!='')-(new.phone!='')-(new.address_ok AND 1)-(new.lat_e6 IS NOT NULL) WHERE id=new.id;
 INSERT INTO hotels_words(rowid,words) VALUES(new.id,new.name_key||' '||new.city||' '||new.address);
END;
CREATE TRIGGER hotels_reword AFTER UPDATE OF name_key,city,address ON hotels
 WHEN new.name_key!=old.name_key OR new.city!=old.city OR new.address!=old.address BEGIN
 UPDATE hotels SET find_key=new.name_key||' '||lower(new.city||' '||new.address) WHERE id=new.id;
 UPDATE hotels_words SET words=new.name_key||' '||new.city||' '||new.address WHERE rowid=new.id;
END;
CREATE TRIGGER hotels_fill AFTER UPDATE OF cover,room_names,phone,address_ok,lat_e6 ON hotels BEGIN
 UPDATE hotels SET thin=15-8*(new.cover!='')-4*(new.room_names!='')-(new.phone!='')-(new.address_ok AND 1)-(new.lat_e6 IS NOT NULL) WHERE id=new.id;
END;

-- Every version a source sent, exactly as sent, for audit.
CREATE TABLE raw_records (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  import_id INTEGER NOT NULL, hash TEXT NOT NULL, body TEXT NOT NULL, created_at TEXT NOT NULL,
  UNIQUE (hotel_id, hash)
);
-- Rooms and rates as the source showed them. Never prices to book at, and
-- never a count of real rooms.
CREATE TABLE observed_rooms (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  name TEXT NOT NULL, rate_kobo INTEGER, seen_at TEXT NOT NULL DEFAULT '', import_id INTEGER NOT NULL,
  UNIQUE (hotel_id, name)
);
CREATE TABLE contacts (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  kind TEXT NOT NULL CHECK (kind IN ('phone','email')),
  raw TEXT NOT NULL, value TEXT NOT NULL, source TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate','approved','rejected')),
  note TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '',
  import_id INTEGER NOT NULL, created_at TEXT NOT NULL,
  UNIQUE (hotel_id, kind, value)
);
CREATE INDEX contacts_value ON contacts (kind, value);
CREATE INDEX contacts_queue ON contacts (status, id);
-- Booking agencies and support lines: never a hotel's own number.
CREATE TABLE blocked_contacts (value TEXT PRIMARY KEY, reason TEXT NOT NULL, created_at TEXT NOT NULL);

CREATE TABLE pins (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  lat_e6 INTEGER NOT NULL, lng_e6 INTEGER NOT NULL,
  source TEXT NOT NULL, evidence TEXT NOT NULL DEFAULT '',
  precision TEXT NOT NULL DEFAULT 'unknown' CHECK (precision IN ('unknown','area','street','building')),
  warning TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate','approved','rejected')),
  decided_by TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL,
  UNIQUE (hotel_id, lat_e6, lng_e6, source)
);
CREATE INDEX pins_queue ON pins (status, id);

CREATE TABLE images (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  sha256 TEXT NOT NULL, original TEXT NOT NULL, source_url TEXT NOT NULL DEFAULT '',
  licence TEXT NOT NULL DEFAULT '', room TEXT NOT NULL DEFAULT '', -- '' when the source doesn't say
  width INTEGER NOT NULL, height INTEGER NOT NULL, bytes INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'staged' CHECK (status IN ('staged','approved','rejected')),
  decided_by TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '',
  import_id INTEGER NOT NULL, created_at TEXT NOT NULL,
  UNIQUE (hotel_id, sha256)
);
CREATE INDEX images_queue ON images (status, id);
CREATE INDEX images_file ON images (sha256, status);

CREATE TABLE duplicates (
  id INTEGER PRIMARY KEY, a INTEGER NOT NULL REFERENCES hotels(id), b INTEGER NOT NULL REFERENCES hotels(id),
  reason TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','different','same')),
  decided_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE (a, b), CHECK (a < b)
);

-- code: an SMS was sent. pending: the phone was proved; that is NOT ownership.
CREATE TABLE claims (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  phone TEXT NOT NULL, name TEXT NOT NULL, role TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL CHECK (status IN ('code','pending','approved','rejected','suspended')),
  code_hash TEXT NOT NULL DEFAULT '', code_expires TEXT NOT NULL DEFAULT '', tries INTEGER NOT NULL DEFAULT 0,
  ip TEXT NOT NULL, verified_at TEXT NOT NULL DEFAULT '',
  evidence_note TEXT NOT NULL DEFAULT '', callback_note TEXT NOT NULL DEFAULT '',
  reason TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', decided_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX claims_one_owner ON claims (hotel_id) WHERE status IN ('approved','suspended');
CREATE INDEX claims_queue ON claims (status, id);
CREATE INDEX claims_recent ON claims (created_at);
CREATE TABLE evidence (
  id INTEGER PRIMARY KEY, claim_id INTEGER NOT NULL REFERENCES claims(id),
  file TEXT NOT NULL UNIQUE, name TEXT NOT NULL, mime TEXT NOT NULL, bytes INTEGER NOT NULL, created_at TEXT NOT NULL
);

CREATE TABLE invites (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  phone TEXT NOT NULL, text TEXT NOT NULL, basis TEXT NOT NULL, -- why we may write to them
  stop_code TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','sending','sent','failed','cancelled')),
  created_by TEXT NOT NULL, sent_by TEXT NOT NULL DEFAULT '', sent_at TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX invites_once ON invites (phone) WHERE status IN ('draft','sending','sent');
CREATE INDEX invites_sent ON invites (sent_at);
CREATE TABLE opt_outs (phone TEXT PRIMARY KEY, created_at TEXT NOT NULL);

-- Visits, counted by day (Lagos). Only totals: nothing here says who came.
-- kind: visitor, page, action, search, missed (a search that found nothing),
-- state, hour, device, source.
CREATE TABLE visits (
  day TEXT NOT NULL, kind TEXT NOT NULL, name TEXT NOT NULL, n INTEGER NOT NULL,
  PRIMARY KEY (kind, day, name)
) WITHOUT ROWID;
CREATE TABLE hotel_visits (
  hotel_id INTEGER NOT NULL, day TEXT NOT NULL,
  found INTEGER NOT NULL DEFAULT 0, opened INTEGER NOT NULL DEFAULT 0, called INTEGER NOT NULL DEFAULT 0, directions INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, hotel_id)
) WITHOUT ROWID;

CREATE TABLE audit (
  id INTEGER PRIMARY KEY, who TEXT NOT NULL, action TEXT NOT NULL, hotel_id INTEGER NOT NULL DEFAULT 0,
  details TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX audit_hotel ON audit (hotel_id, id);
CREATE TRIGGER audit_no_edit BEFORE UPDATE ON audit BEGIN SELECT RAISE(ABORT, 'the audit log cannot be changed'); END;
CREATE TRIGGER audit_no_delete BEFORE DELETE ON audit BEGIN SELECT RAISE(ABORT, 'the audit log cannot be changed'); END;
