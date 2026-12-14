-- A room to show on ghms.ng's "Rooms to book" (T66): each listed hotel's
-- cheapest room type sold online that has a photo. Worked out when the
-- listing is refreshed, like its cover and from-price.
ALTER TABLE listings ADD COLUMN room_name TEXT NOT NULL DEFAULT '';
ALTER TABLE listings ADD COLUMN room_rate_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE listings ADD COLUMN room_photo TEXT NOT NULL DEFAULT '';
-- Work out the new room for every listing on the next refresh.
UPDATE listings SET dirty = dirty + 1;
