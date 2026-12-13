ALTER TABLE listings ADD COLUMN hidden_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE billing_settings ADD COLUMN referral_days INTEGER NOT NULL DEFAULT 0;
CREATE TABLE referrals(
 tenant_id INTEGER PRIMARY KEY REFERENCES tenants(id), referrer INTEGER NOT NULL REFERENCES tenants(id),
 days INTEGER NOT NULL, rewarded_at TEXT, CHECK(tenant_id!=referrer)
);
CREATE TABLE enquiries(
 id INTEGER PRIMARY KEY,kind TEXT NOT NULL,slug TEXT NOT NULL,details TEXT NOT NULL,created_at TEXT NOT NULL
);
CREATE TABLE listing_stats(
 tenant_id INTEGER REFERENCES tenants(id), day TEXT, action TEXT, total INTEGER NOT NULL,
 PRIMARY KEY(tenant_id,day,action)
);
