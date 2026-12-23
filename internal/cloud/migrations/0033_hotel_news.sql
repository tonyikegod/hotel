-- Hotel news (T125): an announcement becomes a post with a kind, an
-- optional photo, and a choice to show it at the top of the page for an
-- urgent notice such as "We are closed today".
ALTER TABLE announcements ADD COLUMN kind TEXT NOT NULL DEFAULT 'news';
ALTER TABLE announcements ADD COLUMN urgent INTEGER NOT NULL DEFAULT 0;
ALTER TABLE announcements ADD COLUMN photo TEXT NOT NULL DEFAULT '';
