-- The admin console's photo, import and follow-up screens (T88).

-- What a photo shows, so a person can work through one kind at a time. First
-- guessed from what the source called it; a person's answer is never guessed over.
ALTER TABLE images ADD COLUMN category TEXT NOT NULL DEFAULT '';
ALTER TABLE images ADD COLUMN category_by TEXT NOT NULL DEFAULT '';
-- 1: chosen by a person as the hotel's main photo.
ALTER TABLE images ADD COLUMN main INTEGER NOT NULL DEFAULT 0;
-- 1: its file was not on the server when we last looked.
ALTER TABLE images ADD COLUMN broken INTEGER NOT NULL DEFAULT 0;
CREATE VIEW image_guess AS SELECT id, CASE
 WHEN r='' THEN ''
 WHEN r LIKE '%exterior%' OR r LIKE '%outside%' OR r LIKE '%building%' OR r LIKE '%front view%' OR r LIKE '%entrance%' OR r LIKE '%gate%' THEN 'exterior'
 WHEN r LIKE '%bath%' OR r LIKE '%toilet%' OR r LIKE '%shower%' THEN 'bathroom'
 WHEN r LIKE '%restaurant%' OR r LIKE '%dining%' OR r LIKE '%bar' OR r LIKE '%bar %' OR r LIKE '%kitchen%' OR r LIKE '%food%' THEN 'restaurant'
 WHEN r LIKE '%pool%' OR r LIKE '%gym%' OR r LIKE '%reception%' OR r LIKE '%lobby%' OR r LIKE '%hall%' OR r LIKE '%garden%' OR r LIKE '%parking%' OR r LIKE '%lounge%' OR r LIKE '%conference%' THEN 'facility'
 WHEN r LIKE '%room%' OR r LIKE '%suite%' OR r LIKE '%deluxe%' OR r LIKE '%standard%' OR r LIKE '%executive%' OR r LIKE '%single%' OR r LIKE '%double%' OR r LIKE '%apartment%' OR r LIKE '%chalet%' THEN 'room'
 ELSE '' END category FROM (SELECT id, lower(trim(room)) r FROM images);
UPDATE images SET category=(SELECT category FROM image_guess g WHERE g.id=images.id) WHERE room!='';
CREATE TRIGGER images_guess AFTER INSERT ON images WHEN new.room!='' AND new.category='' BEGIN
 UPDATE images SET category=(SELECT category FROM image_guess g WHERE g.id=new.id) WHERE id=new.id;
END;
CREATE INDEX images_kind ON images (status, category, id);
CREATE INDEX images_hotel ON images (hotel_id, status, id);
-- Finds one picture used for more than one hotel without reading the table.
CREATE INDEX images_same ON images (sha256, hotel_id) WHERE status!='rejected';
CREATE INDEX images_broken ON images (id) WHERE broken=1;

-- How far an import is, for the import centre.
ALTER TABLE imports ADD COLUMN total INTEGER NOT NULL DEFAULT 0;      -- records in the file, 0 while not counted
ALTER TABLE imports ADD COLUMN tried INTEGER NOT NULL DEFAULT 0;      -- a trial run's place: nothing of it is saved
ALTER TABLE imports ADD COLUMN run_at TEXT NOT NULL DEFAULT '';       -- when it last began or went on,
ALTER TABLE imports ADD COLUMN run_from INTEGER NOT NULL DEFAULT 0;   -- and from which record: for its speed
ALTER TABLE imports ADD COLUMN stop_by TEXT NOT NULL DEFAULT '';      -- who asked it to stop
UPDATE imports SET total=position WHERE status='done';
-- Not by lifecycle: the public search would pick that one, and be slower.
CREATE INDEX hotels_list ON hotels (name_key, id);

-- Winning listed hotels as customers: what we did, who follows up and when.
-- How far a hotel has come is worked out from its record (leadStage), so only
-- what a person says is kept here.
CREATE TABLE leads (
  hotel_id   INTEGER PRIMARY KEY REFERENCES hotels(id),
  said       TEXT NOT NULL DEFAULT '' CHECK (said IN ('','contacted','interested','not_interested')),
  who        TEXT NOT NULL DEFAULT '',   -- the admin who follows up
  due        TEXT NOT NULL DEFAULT '',   -- YYYY-MM-DD
  updated_at TEXT NOT NULL
);
CREATE INDEX leads_due ON leads (due) WHERE due!='';
CREATE TABLE lead_notes (
  id INTEGER PRIMARY KEY, hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  who TEXT NOT NULL, note TEXT NOT NULL, created_at TEXT NOT NULL
);
CREATE INDEX lead_notes_hotel ON lead_notes (hotel_id, id);
