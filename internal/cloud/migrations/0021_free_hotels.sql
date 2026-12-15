-- T70: hotels that use the platform free with no end date: those that signed
-- up while sign-up test mode was on (HMS_SIGNUP_TEST=1), and any hotel the
-- platform admin makes free. Billing skips them: no bills, charges or notices.
ALTER TABLE subscriptions ADD COLUMN free INTEGER NOT NULL DEFAULT 0;
