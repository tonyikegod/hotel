-- The hotel profile (T25): contact details, logo, and the settings that
-- guests, printouts and check-in use. One row, replicated, so the VPS copy can
-- show them on the public page and a replacement PC gets them back on
-- restore. The settings below were kept only on the hotel PC (in meta) until
-- now; their current values are copied in.
CREATE TABLE hotel_profile (
  id                    INTEGER PRIMARY KEY CHECK (id = 1),
  address               TEXT    NOT NULL DEFAULT '',
  phone                 TEXT    NOT NULL DEFAULT '',
  email                 TEXT    NOT NULL DEFAULT '',
  website               TEXT    NOT NULL DEFAULT '',
  logo                  TEXT    NOT NULL DEFAULT '',     -- data:image/png|jpeg;base64,… (at most ~130 KB)
  check_in_time         TEXT    NOT NULL DEFAULT '14:00',
  checkout_time         TEXT    NOT NULL DEFAULT '12:00',
  late_fee_kobo         INTEGER NOT NULL DEFAULT 0,
  late_fee_pct          INTEGER NOT NULL DEFAULT 0,
  registration_required TEXT    NOT NULL DEFAULT '',     -- field keys, comma-separated
  invoice_header        TEXT    NOT NULL DEFAULT '',
  invoice_footer        TEXT    NOT NULL DEFAULT '',
  receipt_width         INTEGER NOT NULL DEFAULT 80,
  updated_at            TEXT    NOT NULL DEFAULT ''
);

INSERT INTO hotel_profile (id, checkout_time, late_fee_kobo, late_fee_pct, registration_required,
                           invoice_header, invoice_footer, receipt_width)
SELECT 1,
  COALESCE(NULLIF((SELECT value FROM meta WHERE key = 'checkout_time'), ''), '12:00'),
  CAST(COALESCE(NULLIF((SELECT value FROM meta WHERE key = 'late_fee_kobo'), ''), '0') AS INTEGER),
  CAST(COALESCE(NULLIF((SELECT value FROM meta WHERE key = 'late_fee_pct'), ''), '0') AS INTEGER),
  COALESCE((SELECT value FROM meta WHERE key = 'registration_required'), ''),
  COALESCE((SELECT value FROM meta WHERE key = 'invoice_header'), ''),
  COALESCE((SELECT value FROM meta WHERE key = 'invoice_footer'), ''),
  CASE (SELECT value FROM meta WHERE key = 'receipt_width') WHEN '58' THEN 58 ELSE 80 END;
