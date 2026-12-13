-- Platform messages use tenant 0. No destination, message body or OTP is retained.
CREATE TABLE message_usage (
 day TEXT NOT NULL, tenant_id INTEGER NOT NULL, channel TEXT NOT NULL, purpose TEXT NOT NULL,
 accepted INTEGER NOT NULL DEFAULT 0, failed INTEGER NOT NULL DEFAULT 0,
 last_at TEXT NOT NULL, PRIMARY KEY(day,tenant_id,channel,purpose)
);
CREATE TABLE delivery_settings (
 channel TEXT PRIMARY KEY CHECK(channel IN ('sms','email')),
 sealed BLOB NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE support_tasks(
 id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL REFERENCES tenants(id),
 subject TEXT NOT NULL, priority TEXT NOT NULL, due TEXT NOT NULL,
 author TEXT NOT NULL, created_at TEXT NOT NULL, closed_at TEXT, closed_by TEXT
);
CREATE INDEX tasks_hotel ON support_tasks(tenant_id,closed_at);
CREATE INDEX payments_activity ON payments(updated_at DESC);
CREATE TABLE usage_start(id INTEGER PRIMARY KEY CHECK(id=1), started TEXT NOT NULL);
INSERT INTO usage_start VALUES(1,strftime('%Y-%m-%dT%H:%M:%SZ','now'));
