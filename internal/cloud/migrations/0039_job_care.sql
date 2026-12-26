-- T152: promoted job posts, reports, an automatic first look, and switches.
CREATE TABLE job_settings (
  id          INTEGER PRIMARY KEY CHECK (id=1),
  show_on     INTEGER NOT NULL DEFAULT 1, -- the jobs pages as a whole
  people_on   INTEGER NOT NULL DEFAULT 1, -- job seekers may post
  ads_on      INTEGER NOT NULL DEFAULT 1, -- hotels may post
  sms_on      INTEGER NOT NULL DEFAULT 1, -- job seekers may confirm by SMS
  email_on    INTEGER NOT NULL DEFAULT 1, -- and by email
  promote_on  INTEGER NOT NULL DEFAULT 0, -- paid promotion: the owner switches it on
  price_kobo  INTEGER NOT NULL DEFAULT 100000,
  days        INTEGER NOT NULL DEFAULT 7,
  hide_after  INTEGER NOT NULL DEFAULT 3, -- this many people reporting hides a post until a person looks; 0 never
  alert_email TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL DEFAULT '',
  updated_by  TEXT    NOT NULL DEFAULT ''
);
INSERT INTO job_settings(id) VALUES(1);

-- hold: '' shows; 'scan' or 'reports' waits for a person.
-- scan: '' for posts from before, else ok, check or hold, with why in words.
-- cleared: the text a person said is fine, so it isn't held for it again.
ALTER TABLE job_ads ADD COLUMN boosted_until TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN hold TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN scan TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN scan_why TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN cleared TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN cleared_at TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN boosted_until TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN hold TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN scan TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN scan_why TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN cleared TEXT NOT NULL DEFAULT '';
ALTER TABLE job_seekers ADD COLUMN cleared_at TEXT NOT NULL DEFAULT '';

CREATE TABLE job_boosts (
  id          INTEGER PRIMARY KEY,
  kind        TEXT    NOT NULL CHECK (kind IN ('ad','person')),
  post_id     INTEGER NOT NULL, -- 0 once the post is gone
  what        TEXT    NOT NULL, -- the post in words, for the console
  ref         TEXT    NOT NULL UNIQUE,
  amount_kobo INTEGER NOT NULL,
  days        INTEGER NOT NULL,
  status      TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','paid','review','refunded')),
  why         TEXT    NOT NULL DEFAULT '', -- why it needs a person
  paid_kobo   INTEGER NOT NULL DEFAULT 0,
  created_at  TEXT    NOT NULL,
  paid_at     TEXT    NOT NULL DEFAULT '',
  ends_at     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX job_boosts_post ON job_boosts(kind, post_id);

CREATE TABLE job_reports (
  id         INTEGER PRIMARY KEY,
  kind       TEXT    NOT NULL CHECK (kind IN ('ad','person')),
  post_id    INTEGER NOT NULL,
  why        TEXT    NOT NULL,
  note       TEXT    NOT NULL DEFAULT '',
  reporter   TEXT    NOT NULL, -- a fingerprint, never the address itself
  status     TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open','removed','fine')),
  decided_by TEXT    NOT NULL DEFAULT '',
  decided_at TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL
);
CREATE UNIQUE INDEX job_reports_once ON job_reports(kind, post_id, reporter) WHERE status='open';
CREATE INDEX job_reports_queue ON job_reports(status, kind, post_id);

-- SQLite may give a deleted post's number to a new one, so what belonged to
-- the old post goes with it.
CREATE TRIGGER job_seeker_gone AFTER DELETE ON job_seekers BEGIN
  DELETE FROM job_reports WHERE kind='person' AND post_id=old.id;
  UPDATE job_boosts SET post_id=0 WHERE kind='person' AND post_id=old.id;
END;
CREATE TRIGGER job_ad_gone AFTER DELETE ON job_ads BEGIN
  DELETE FROM job_reports WHERE kind='ad' AND post_id=old.id;
  UPDATE job_boosts SET post_id=0 WHERE kind='ad' AND post_id=old.id;
END;
