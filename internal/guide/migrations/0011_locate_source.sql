-- Which list of places a run looked in (T141). Its proposed positions carry
-- the same name, so each source can be judged, and taken back, on its own.
ALTER TABLE locate_runs ADD COLUMN source TEXT NOT NULL DEFAULT 'OpenStreetMap';
