-- Guest payments: who got the money, never forgotten, and paid back (T192).
--
-- subaccount: the hotel's Paystack account the checkout was made for, kept
-- with the payment so a later change of account can't alter what is expected.
-- Empty on payments from before.
ALTER TABLE payments ADD COLUMN subaccount TEXT NOT NULL DEFAULT '';
-- ask_at: when to ask Paystack about a checkout nobody has told us about.
-- '' is never. asked counts the clear answers.
ALTER TABLE payments ADD COLUMN ask_at TEXT NOT NULL DEFAULT '';
ALTER TABLE payments ADD COLUMN asked INTEGER NOT NULL DEFAULT 0;
-- problem: money arrived but something doesn't fit, for a person to look at.
-- amount: not what was asked for. account: it went to another account.
-- account_unknown: Paystack didn't say which account. no_answer: Paystack
-- could not be asked for three days.
ALTER TABLE payments ADD COLUMN problem TEXT NOT NULL DEFAULT '' CHECK (problem IN ('','amount','account','account_unknown','no_answer'));
-- What the guest has got back, as the hotel's own bill or Paystack shows it.
ALTER TABLE payments ADD COLUMN refunded_kobo INTEGER NOT NULL DEFAULT 0;

UPDATE payments SET ask_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
 WHERE method = 'paystack' AND (status = 'pending' OR (status = 'abandoned' AND created_at > strftime('%Y-%m-%dT%H:%M:%SZ','now','-7 days')));
CREATE INDEX payments_ask ON payments (ask_at) WHERE ask_at != '';

-- Refunds made at Paystack, as its signed notices tell them. This follows a
-- refund; it never makes one, and it writes nothing on the hotel's bill. The
-- bill stays the record: staff put the refund there, as for any other.
CREATE TABLE paystack_refunds (
  id          INTEGER PRIMARY KEY,
  payment_id  INTEGER NOT NULL REFERENCES payments(id),
  amount_kobo INTEGER NOT NULL CHECK (amount_kobo > 0),
  reference   TEXT    NOT NULL DEFAULT '',   -- Paystack's name for it; not sent in the first notices
  state       TEXT    NOT NULL CHECK (state IN ('sent','needs_details','confirmed','failed')),
  created_at  TEXT    NOT NULL,
  updated_at  TEXT    NOT NULL
);
CREATE INDEX paystack_refunds_payment ON paystack_refunds (payment_id);
CREATE UNIQUE INDEX paystack_refunds_reference ON paystack_refunds (payment_id, reference) WHERE reference != '';
