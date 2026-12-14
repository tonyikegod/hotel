-- House rules on the booking page (T63): {"smoking":"not_allowed",...},
-- only rules the hotel has answered. The policies text stays as the note.
ALTER TABLE public_pages ADD COLUMN rules TEXT NOT NULL DEFAULT '{}';
