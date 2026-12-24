-- T136: when search engines (IndexNow) were last told about a hotel's own
-- page. Empty means never: every hotel is told once after this update.
ALTER TABLE tenants ADD COLUMN search_told_at TEXT NOT NULL DEFAULT '';
