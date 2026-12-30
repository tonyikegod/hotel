-- A decision that two records are one hotel can be taken back (T196).
-- kept is the record that stayed, was what the other one was before it was
-- put away. Of earlier decisions the kept record is known when only one of
-- the two is archived; what the other was isn't, so it would come back as a
-- draft for a person to look at.
ALTER TABLE duplicates ADD COLUMN kept INTEGER NOT NULL DEFAULT 0;
ALTER TABLE duplicates ADD COLUMN was  TEXT    NOT NULL DEFAULT 'draft';
UPDATE duplicates SET kept = CASE
    WHEN (SELECT lifecycle FROM hotels WHERE id=a)='archived' AND (SELECT lifecycle FROM hotels WHERE id=b)!='archived' THEN b
    WHEN (SELECT lifecycle FROM hotels WHERE id=b)='archived' AND (SELECT lifecycle FROM hotels WHERE id=a)!='archived' THEN a
    ELSE 0 END
  WHERE status='same';
