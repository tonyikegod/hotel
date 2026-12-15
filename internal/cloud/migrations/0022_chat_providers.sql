-- Preserve existing encrypted provider records and their associated channel names.
CREATE TABLE expanded_delivery_settings (
 channel TEXT PRIMARY KEY CHECK(channel IN ('sms','email','telegram','whatsapp')),
 sealed BLOB NOT NULL, updated_at TEXT NOT NULL
);
INSERT INTO expanded_delivery_settings SELECT channel,sealed,updated_at FROM delivery_settings;
DROP TABLE delivery_settings;
ALTER TABLE expanded_delivery_settings RENAME TO delivery_settings;
