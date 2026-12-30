-- Reviews say more, and can be reported (T189).
--
-- The six parts of a stay: 1 to 5, or 0 when the guest didn't rate that
-- part. 0 is "not known" and never counts in an average. Older reviews have
-- none. stayed is the month the guest left ("2026-12"), never the day, so a
-- review can't be matched to one guest's dates.
ALTER TABLE stay_reviews ADD COLUMN clean      INTEGER NOT NULL DEFAULT 0 CHECK (clean      BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN staff      INTEGER NOT NULL DEFAULT 0 CHECK (staff      BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN comfort    INTEGER NOT NULL DEFAULT 0 CHECK (comfort    BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN place      INTEGER NOT NULL DEFAULT 0 CHECK (place      BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN facilities INTEGER NOT NULL DEFAULT 0 CHECK (facilities BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN value      INTEGER NOT NULL DEFAULT 0 CHECK (value      BETWEEN 0 AND 5);
ALTER TABLE stay_reviews ADD COLUMN stayed TEXT NOT NULL DEFAULT '';
CREATE INDEX stay_reviews_shown ON stay_reviews (tenant_id, submitted_at) WHERE rating IS NOT NULL AND removed = 0;

-- "Something is wrong with this review". A person at ghms.ng decides; a
-- report never hides a review by itself. One open report per review: more of
-- them only count up, so many reports can't fill the list or look like proof.
CREATE TABLE review_reports (
  id         INTEGER PRIMARY KEY,
  review_id  INTEGER NOT NULL REFERENCES stay_reviews(id),
  why        TEXT    NOT NULL CHECK (why IN ('private','abuse','fake','other_hotel','other')),
  words      TEXT    NOT NULL DEFAULT '',
  from_hotel INTEGER NOT NULL DEFAULT 0,        -- 1: the hotel reported it (they gain from it going)
  times      INTEGER NOT NULL DEFAULT 1,
  created_at TEXT    NOT NULL,
  decided    TEXT    NOT NULL DEFAULT '' CHECK (decided IN ('','kept','removed')),
  decided_at TEXT    NOT NULL DEFAULT '',
  decided_by TEXT    NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX review_reports_open ON review_reports (review_id) WHERE decided = '';
