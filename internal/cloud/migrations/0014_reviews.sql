ALTER TABLE listings ADD COLUMN review_sms INTEGER NOT NULL DEFAULT 0;
CREATE TABLE stay_reviews(
 id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL REFERENCES tenants(id),booking_ref TEXT NOT NULL,
 token_hash TEXT UNIQUE,created_at TEXT NOT NULL,rating INTEGER CHECK(rating BETWEEN 1 AND 5),
 comment TEXT NOT NULL DEFAULT '',reply TEXT NOT NULL DEFAULT '',submitted_at TEXT,removed INTEGER NOT NULL DEFAULT 0,
 UNIQUE(tenant_id,booking_ref)
);
CREATE TRIGGER review_updated AFTER UPDATE ON stay_reviews BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
ALTER TABLE listings ADD COLUMN test_booking INTEGER NOT NULL DEFAULT 0;
CREATE INDEX signup_cap ON signups(created_at);
