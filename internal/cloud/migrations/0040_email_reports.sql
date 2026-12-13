-- The owner's daily email report and weekly digest (T30).
-- Numbered 0040 in this task's working range; renamed to the next free
-- number before merge.
--
-- A hotel with no row here gets the defaults: both emails on, sent at 07:00
-- Lagos time. last_daily is the date of the last daily email; last_weekly
-- is the first day of the last week sent. Claiming the date before sending
-- is what makes each email go once, even with several loops running.
CREATE TABLE email_reports (
  tenant_id   INTEGER PRIMARY KEY REFERENCES tenants(id),
  daily_on    INTEGER NOT NULL DEFAULT 1,
  weekly_on   INTEGER NOT NULL DEFAULT 1,
  send_at     TEXT    NOT NULL DEFAULT '07:00',
  last_daily  TEXT    NOT NULL DEFAULT '',
  last_weekly TEXT    NOT NULL DEFAULT '',
  updated_at  TEXT    NOT NULL DEFAULT ''
);
