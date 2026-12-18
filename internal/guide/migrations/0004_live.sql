-- Putting many listed hotels on the site, by rules and on the record (T85).

-- What a source says about the number of rooms. Shown as "reported", never as
-- rooms that can be booked.
ALTER TABLE hotels ADD COLUMN reported_rooms INTEGER NOT NULL DEFAULT 0;
-- 0: the name says it is a test record, or isn't a name at all.
ALTER TABLE hotels ADD COLUMN name_ok INTEGER NOT NULL DEFAULT 1;
-- 1: a hotel with this name in this state has already joined the platform.
ALTER TABLE hotels ADD COLUMN joined_like INTEGER NOT NULL DEFAULT 0;
-- Why we may publish it, who said so and when. Nothing is public without.
ALTER TABLE hotels ADD COLUMN publish_basis TEXT NOT NULL DEFAULT '';
ALTER TABLE hotels ADD COLUMN publish_by TEXT NOT NULL DEFAULT '';
ALTER TABLE hotels ADD COLUMN publish_at TEXT NOT NULL DEFAULT '';
-- The facts a person set here, as ",name,address,". An import never changes
-- those, and goes on updating the rest. This takes the place of "locked",
-- which froze the whole record once it was published.
ALTER TABLE hotels ADD COLUMN fixed TEXT NOT NULL DEFAULT '';
UPDATE hotels SET fixed=',name,state,city,lga,address,type,' WHERE id IN (SELECT hotel_id FROM audit WHERE action='edit');
CREATE INDEX duplicates_open ON duplicates (b, a) WHERE status='open';
