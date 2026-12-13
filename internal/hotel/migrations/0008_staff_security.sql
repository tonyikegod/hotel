-- Staff password safety (never replicated: the staff table stays at the hotel).
-- must_change_password: set after an admin reset or an import; the person
--   can do nothing else until they choose their own password.
-- failed_logins / locked_until: 5 wrong passwords lock the login for 15 minutes.
-- token_version: part of every login token; raising it signs the person out
--   on every device. Starts at 0 so tokens issued before this upgrade stay valid.
ALTER TABLE staff ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;
ALTER TABLE staff ADD COLUMN failed_logins        INTEGER NOT NULL DEFAULT 0;
ALTER TABLE staff ADD COLUMN locked_until         TEXT    NOT NULL DEFAULT '';
ALTER TABLE staff ADD COLUMN token_version        INTEGER NOT NULL DEFAULT 0;
ALTER TABLE staff ADD COLUMN password_changed_at  TEXT    NOT NULL DEFAULT '';
