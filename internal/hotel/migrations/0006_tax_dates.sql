-- A tax applies to stays checking in on or after effective_from, and before
-- effective_to (empty = still in force). Adding, changing or stopping a tax
-- never changes bills for stays that started before.
ALTER TABLE taxes ADD COLUMN effective_from TEXT NOT NULL DEFAULT '';
ALTER TABLE taxes ADD COLUMN effective_to   TEXT NOT NULL DEFAULT '';
-- Taxes set up before this change start from the day they were created.
UPDATE taxes SET effective_from = substr(updated_at, 1, 10) WHERE effective_from = '';
