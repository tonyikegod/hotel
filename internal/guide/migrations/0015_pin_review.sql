-- What the reviewer wrote is kept beside what the source said, not over it
-- (T149). Until now it took its place: for positions decided before, that text
-- is the reviewer's, so it is copied. The source's own words are still in
-- locate_items for positions that came from a run.
ALTER TABLE pins ADD COLUMN review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE pins ADD COLUMN proposed_precision TEXT NOT NULL DEFAULT ''; -- how exact the source said it is
UPDATE pins SET review_note=evidence WHERE decided_at!='';
