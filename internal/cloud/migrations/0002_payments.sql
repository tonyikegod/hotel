-- Online payments (Paystack). Each hotel is paid through its own Paystack
-- subaccount, so money settles to the hotel's bank account.
ALTER TABLE tenants ADD COLUMN paystack_subaccount TEXT NOT NULL DEFAULT '';
ALTER TABLE tenants ADD COLUMN pay_online INTEGER NOT NULL DEFAULT 0;

-- Also the outbox: a payment stays 'paid' until the hotel's system has put it
-- on the guest's bill and confirmed the booking. If the hotel is offline when
-- the money arrives, it is delivered as soon as the hotel reconnects.
CREATE TABLE payments (
  id          INTEGER PRIMARY KEY,
  tenant_id   INTEGER NOT NULL REFERENCES tenants(id),
  booking_ref TEXT    NOT NULL,
  reference   TEXT    NOT NULL UNIQUE,
  amount_kobo INTEGER NOT NULL CHECK (amount_kobo > 0),
  email       TEXT    NOT NULL,
  guest_name  TEXT    NOT NULL DEFAULT '',
  -- pending:       guest sent to Paystack
  -- paid:          Paystack confirmed the money; not yet on the hotel's bill
  -- confirmed:     on the bill, booking confirmed
  -- refund_needed: paid, but the room was gone by then
  -- abandoned:     guest never paid
  status      TEXT    NOT NULL CHECK (status IN ('pending','paid','confirmed','refund_needed','abandoned')),
  attempts    INTEGER NOT NULL DEFAULT 0,
  last_error  TEXT    NOT NULL DEFAULT '',
  created_at  TEXT    NOT NULL,
  updated_at  TEXT    NOT NULL
);
CREATE INDEX payments_tenant ON payments (tenant_id, status);
CREATE INDEX payments_status ON payments (status);
