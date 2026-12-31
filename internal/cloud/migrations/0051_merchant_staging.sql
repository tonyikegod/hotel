-- Additive only: existing tenants, subaccounts, payments and refunds stay intact.
-- A credential candidate is not an active or verified merchant account.
CREATE TABLE hotel_merchant_candidates (
 token TEXT PRIMARY KEY,
 tenant_id INTEGER NOT NULL REFERENCES tenants(id),
 provider TEXT NOT NULL CHECK(provider = 'paystack'),
 ciphertext BLOB NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('staged','superseded')),
 created_at TEXT NOT NULL,
 CHECK((state = 'staged' AND length(ciphertext) > 0) OR (state = 'superseded' AND length(ciphertext) = 0))
);
CREATE UNIQUE INDEX hotel_merchant_one_candidate ON hotel_merchant_candidates(tenant_id) WHERE state = 'staged';
