-- The photo centre (T89): permission is written once and covers many photos,
-- and large decisions run in the background.

-- Who allowed us to show photos, and what they allowed. Never deleted: one
-- that is taken back is ended, and its photos leave the public site.
CREATE TABLE permissions (
  id         INTEGER PRIMARY KEY,
  scope      TEXT NOT NULL CHECK (scope IN ('photos','hotels','import')),
  import_id  INTEGER NOT NULL DEFAULT 0,   -- scope import: every photo of that import
  giver      TEXT NOT NULL,                -- who gave it, and as what
  how        TEXT NOT NULL CHECK (how IN ('letter','email','message','contract','licence')),
  given_on   TEXT NOT NULL,                -- YYYY-MM-DD
  details    TEXT NOT NULL,                -- what it allows, and where the original is kept
  file TEXT NOT NULL DEFAULT '', file_name TEXT NOT NULL DEFAULT '', mime TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL, created_at TEXT NOT NULL,
  ended_by   TEXT NOT NULL DEFAULT '', ended_at TEXT NOT NULL DEFAULT '', ended_why TEXT NOT NULL DEFAULT ''
);
CREATE TABLE permission_hotels (
  permission_id INTEGER NOT NULL REFERENCES permissions(id), hotel_id INTEGER NOT NULL REFERENCES hotels(id),
  PRIMARY KEY (permission_id, hotel_id)
) WITHOUT ROWID;
CREATE INDEX permission_hotels_hotel ON permission_hotels (hotel_id);
CREATE TABLE permission_photos (
  permission_id INTEGER NOT NULL REFERENCES permissions(id), image_id INTEGER NOT NULL REFERENCES images(id),
  PRIMARY KEY (permission_id, image_id)
) WITHOUT ROWID;
CREATE INDEX permission_photos_image ON permission_photos (image_id);

-- The permission that covers a photo, 0 for none.
ALTER TABLE images ADD COLUMN permission_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX images_permission ON images (permission_id, status, id) WHERE permission_id!=0;
-- The same for a photo that is imported later.
CREATE TRIGGER images_permitted AFTER INSERT ON images WHEN new.permission_id=0 AND EXISTS(SELECT 1 FROM permissions WHERE ended_at='' AND scope!='photos') BEGIN
 UPDATE images SET permission_id=coalesce((SELECT p.id FROM permissions p WHERE p.ended_at='' AND (
   p.scope='hotels' AND EXISTS(SELECT 1 FROM permission_hotels x WHERE x.permission_id=p.id AND x.hotel_id=new.hotel_id)
   OR p.scope='import' AND p.import_id=new.import_id) ORDER BY p.scope='import',p.id LIMIT 1),0) WHERE id=new.id;
END;

-- Approving or rejecting many photos. What was chosen is kept in photo_job_items,
-- so a job that is cut off goes on with exactly what is left.
CREATE TABLE photo_jobs (
  id INTEGER PRIMARY KEY, action TEXT NOT NULL CHECK (action IN ('approve','reject')),
  what TEXT NOT NULL DEFAULT '',                 -- the choice, in words
  status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','stopped','failed','done')),
  total INTEGER NOT NULL, ok INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0, failed INTEGER NOT NULL DEFAULT 0,
  note TEXT NOT NULL DEFAULT '', stop_by TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL, created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '', beat_at TEXT NOT NULL DEFAULT '', finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX photo_jobs_open ON photo_jobs (status) WHERE status IN ('queued','running');
CREATE TABLE photo_job_items (
  job_id INTEGER NOT NULL REFERENCES photo_jobs(id), image_id INTEGER NOT NULL,
  result TEXT NOT NULL DEFAULT '',               -- '' waiting, skipped or failed; done ones leave the table
  why TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (job_id, image_id)
) WITHOUT ROWID;
