-- Publishing and taking back many photos at once (T92). Only adds.

-- What each job did to each photo, so it can be looked up and undone.
CREATE TABLE photo_log (
  job_id INTEGER NOT NULL REFERENCES photo_jobs(id), image_id INTEGER NOT NULL, hotel_id INTEGER NOT NULL,
  was TEXT NOT NULL, now TEXT NOT NULL,          -- staged, approved, rejected
  was_main INTEGER NOT NULL DEFAULT 0,
  permission_id INTEGER NOT NULL DEFAULT 0,      -- what publishing rested on
  at TEXT NOT NULL,
  PRIMARY KEY (job_id, image_id)
) WITHOUT ROWID;
CREATE INDEX photo_log_image ON photo_log (image_id, job_id);
CREATE INDEX photo_log_hotel ON photo_log (job_id, hotel_id);
CREATE TRIGGER photo_log_no_edit BEFORE UPDATE ON photo_log BEGIN SELECT RAISE(ABORT, 'the photo log cannot be changed'); END;
CREATE TRIGGER photo_log_no_delete BEFORE DELETE ON photo_log BEGIN SELECT RAISE(ABORT, 'the photo log cannot be changed'); END;

-- kind says more than action: 'unpublish' hides photos and leaves them waiting,
-- 'undo' puts back what job undo_of did. To a program that doesn't know them
-- both are a "reject": whatever goes wrong, a photo is hidden, never shown.
ALTER TABLE photo_jobs ADD COLUMN kind TEXT NOT NULL DEFAULT '';
ALTER TABLE photo_jobs ADD COLUMN undo_of INTEGER NOT NULL DEFAULT 0;
ALTER TABLE photo_jobs ADD COLUMN worked_ms INTEGER NOT NULL DEFAULT 0; -- time spent working, pauses left out
CREATE INDEX photo_jobs_undo ON photo_jobs (undo_of) WHERE undo_of!=0;

-- What the machine sees in a photo. Hints only.
ALTER TABLE images ADD COLUMN look TEXT NOT NULL DEFAULT '';        -- the same for two copies of one picture
ALTER TABLE images ADD COLUMN graphic INTEGER NOT NULL DEFAULT -1;  -- 1: may be a logo or a drawing; -1 not looked at
ALTER TABLE images ADD COLUMN damage TEXT NOT NULL DEFAULT '';      -- why broken=1: missing or corrupt
UPDATE images SET damage='missing' WHERE broken=1;
CREATE INDEX images_unseen ON images (id) WHERE graphic=-1;
CREATE INDEX images_look ON images (hotel_id, look, id) WHERE look!='';

-- More kinds of photo, worked out only from what the source called it.
DROP TRIGGER images_guess;
DROP VIEW image_guess;
CREATE VIEW image_guess AS SELECT id, CASE
 WHEN r='' THEN ''
 WHEN r LIKE '%entrance%' OR r LIKE '%gate%' THEN 'entrance'
 WHEN r LIKE '%exterior%' OR r LIKE '%outside%' OR r LIKE '%building%' OR r LIKE '%front view%' OR r LIKE '%facade%' THEN 'exterior'
 WHEN r LIKE '%bath%' OR r LIKE '%toilet%' OR r LIKE '%shower%' THEN 'bathroom'
 WHEN r LIKE '%reception%' OR r LIKE '%lobby%' OR r LIKE '%front desk%' THEN 'reception'
 WHEN r LIKE '%restaurant%' OR r LIKE '%dining%' OR r LIKE '%kitchen%' OR r LIKE '%food%' THEN 'restaurant'
 WHEN r LIKE 'bar' OR r LIKE '% bar' OR r LIKE 'bar %' OR r LIKE '% bar %' THEN 'bar'
 WHEN r LIKE '%pool%' THEN 'pool'
 WHEN r LIKE '%conference%' OR r LIKE '%meeting%' OR r LIKE '%board room%' OR r LIKE '%boardroom%' THEN 'conference'
 WHEN r LIKE '%event%' OR r LIKE '%banquet%' OR r LIKE '%wedding%' OR r LIKE '% hall%' OR r='hall' THEN 'event'
 WHEN r LIKE '%gym%' OR r LIKE '%fitness%' THEN 'gym'
 WHEN r LIKE '%parking%' OR r LIKE '%car park%' THEN 'parking'
 WHEN r LIKE '%garden%' THEN 'garden'
 WHEN r LIKE '%lounge%' THEN 'facility'
 WHEN r LIKE '%suite%' THEN 'suite'
 WHEN r LIKE '%executive%' THEN 'room_executive'
 WHEN r LIKE '%deluxe%' THEN 'room_deluxe'
 WHEN r LIKE '%standard%' THEN 'room_standard'
 WHEN r LIKE '%room%' OR r LIKE '%single%' OR r LIKE '%double%' OR r LIKE '%apartment%' OR r LIKE '%chalet%' THEN 'room'
 ELSE '' END category FROM (SELECT id, lower(trim(room)) r FROM images);
UPDATE images SET category=(SELECT category FROM image_guess g WHERE g.id=images.id) WHERE room!='' AND category_by='';
CREATE TRIGGER images_guess AFTER INSERT ON images WHEN new.room!='' AND new.category='' BEGIN
 UPDATE images SET category=(SELECT category FROM image_guess g WHERE g.id=new.id) WHERE id=new.id;
END;
