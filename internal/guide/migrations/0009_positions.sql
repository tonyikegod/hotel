-- Better positions from our own map (T109).

-- The named roads within 300 m of a hotel on the map, one a line. When the
-- address on our record names one of them, the name and the street agree.
ALTER TABLE map_places ADD COLUMN streets TEXT NOT NULL DEFAULT '';
-- 1: the map has this hotel's name, beside a road its address names. Still
-- only a proposal, until a person approves it.
ALTER TABLE pins ADD COLUMN street_ok INTEGER NOT NULL DEFAULT 0;
-- The map is read once more, now for roads and neighbourhoods too
-- (map_places.hotel = 2: a town or a neighbourhood).
DELETE FROM map_read;
