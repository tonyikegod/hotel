-- What each guest receipt said when it was given (T242), so that a genuine
-- one can be told from a false one whatever happens afterwards. A new row
-- only when the money on the receipt changes. Never changed or deleted. No
-- name, phone, room or date of the stay. check_code is the random end of the
-- code in the QR.
CREATE TABLE receipt_issues (
  tenant_id     INTEGER NOT NULL,
  booking_ref   TEXT    NOT NULL,
  n             INTEGER NOT NULL,
  check_code    TEXT    NOT NULL,
  fingerprint   TEXT    NOT NULL,
  total_kobo    INTEGER NOT NULL,
  paid_kobo     INTEGER NOT NULL,
  refunded_kobo INTEGER NOT NULL,
  company_kobo  INTEGER NOT NULL,
  balance_kobo  INTEGER NOT NULL,
  issued_at     TEXT    NOT NULL,
  PRIMARY KEY (tenant_id, booking_ref, n)
) WITHOUT ROWID;
CREATE TRIGGER receipt_issues_stay BEFORE UPDATE ON receipt_issues BEGIN SELECT raise(ABORT, 'a receipt that was given is never changed'); END;
