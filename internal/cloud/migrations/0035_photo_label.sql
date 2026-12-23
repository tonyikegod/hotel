-- What a photo of the hotel shows (T127), picked by the owner: frontage,
-- reception, pool and so on. '' when not given.
ALTER TABLE photos ADD COLUMN label TEXT NOT NULL DEFAULT '';
