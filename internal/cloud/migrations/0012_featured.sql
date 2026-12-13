ALTER TABLE billing_settings ADD COLUMN week_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_settings ADD COLUMN month_kobo INTEGER NOT NULL DEFAULT 0;
ALTER TABLE billing_settings ADD COLUMN slots INTEGER NOT NULL DEFAULT 6;
CREATE TABLE featured(
 id INTEGER PRIMARY KEY, tenant_id INTEGER REFERENCES tenants(id) NOT NULL,
 state TEXT NOT NULL, starts_at TEXT NOT NULL, ends_at TEXT NOT NULL,
 source TEXT NOT NULL CHECK(source IN ('admin','paid')),amount_kobo INTEGER NOT NULL,
 paystack_ref TEXT UNIQUE, created_at TEXT NOT NULL, created_by TEXT NOT NULL,
 status TEXT NOT NULL, days INTEGER DEFAULT 0
);
CREATE INDEX featured_state ON featured(state,status,ends_at);
CREATE TRIGGER feature_added AFTER INSERT ON featured BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
CREATE TRIGGER feature_updated AFTER UPDATE ON featured BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
