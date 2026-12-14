-- Never silently route new bookings through the former platform subaccount.
UPDATE tenants SET pay_online=0, paystack_subaccount='';
CREATE TABLE hotel_gateways (
 id INTEGER PRIMARY KEY,
 tenant_id INTEGER NOT NULL REFERENCES tenants(id),
 provider TEXT NOT NULL CHECK(provider IN ('paystack','flutterwave','kora','opay','monnify')),
 sealed BLOB NOT NULL,
 active INTEGER NOT NULL CHECK(active IN (0,1)),
 created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX hotel_active_gateway ON hotel_gateways(tenant_id) WHERE active=1;
-- A checkout keeps the merchant account it started with, even after a switch.
ALTER TABLE payments ADD COLUMN gateway_id INTEGER REFERENCES hotel_gateways(id);
ALTER TABLE payments ADD COLUMN provider TEXT NOT NULL DEFAULT 'paystack';
ALTER TABLE payments ADD COLUMN verify_after TEXT NOT NULL DEFAULT '';
CREATE INDEX due_guest_payments ON payments(verify_after) WHERE status IN ('pending','abandoned');
CREATE INDEX hotel_gateway_pending ON payments(gateway_id,status,created_at);
CREATE UNIQUE INDEX one_guest_checkout ON payments(tenant_id,booking_ref) WHERE gateway_id IS NOT NULL;
