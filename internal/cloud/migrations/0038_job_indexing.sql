-- T138: telling search engines about each job at once.
-- google_state is what Google was last told: '' never, 'live' or 'gone'.
ALTER TABLE job_ads ADD COLUMN google_state TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN google_told_at TEXT NOT NULL DEFAULT '';
ALTER TABLE job_ads ADD COLUMN google_error TEXT NOT NULL DEFAULT '';
-- When IndexNow (Bing and others) was last told about the job.
ALTER TABLE job_ads ADD COLUMN indexnow_told_at TEXT NOT NULL DEFAULT '';

-- The Google Indexing API key is kept sealed with the other providers.
CREATE TABLE expanded_delivery_settings (
  channel TEXT PRIMARY KEY CHECK (channel IN ('sms','email','telegram','whatsapp','google')),
  sealed BLOB NOT NULL,
  updated_at TEXT NOT NULL
);
INSERT INTO expanded_delivery_settings SELECT channel,sealed,updated_at FROM delivery_settings;
DROP TABLE delivery_settings;
ALTER TABLE expanded_delivery_settings RENAME TO delivery_settings;
