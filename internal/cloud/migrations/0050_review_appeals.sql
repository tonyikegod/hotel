-- A guest asks for a second look at their removed review (T195). One for
-- each review: a second removal of the same words is final.
CREATE TABLE review_appeals (
  id         INTEGER PRIMARY KEY,
  review_id  INTEGER NOT NULL UNIQUE REFERENCES stay_reviews(id),
  words      TEXT    NOT NULL,
  created_at TEXT    NOT NULL,
  decided    TEXT    NOT NULL DEFAULT '' CHECK (decided IN ('','back','stays_off')),
  decided_at TEXT    NOT NULL DEFAULT '',
  decided_by TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX review_appeals_open ON review_appeals (id) WHERE decided = '';

-- The average, the stars and the parts of a stay are added up whenever a
-- hotel's page opens. With the figures alone in an index, the words of the
-- reviews are never read for it.
CREATE INDEX stay_reviews_figures ON stay_reviews (tenant_id, removed, rating, clean, staff, comfort, place, facilities, value) WHERE rating IS NOT NULL AND removed = 0;
