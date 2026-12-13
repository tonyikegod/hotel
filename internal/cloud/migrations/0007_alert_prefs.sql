-- Owner alert switches and quiet hours (T29).
-- Numbered 0007 because T04 (subscriptions) takes 0006 on its own branch;
-- renumbered to the next free number before merge if needed.
CREATE TABLE alert_prefs (
  tenant_id  INTEGER PRIMARY KEY REFERENCES tenants(id),
  -- JSON object of alert kind -> on/off. Kinds missing here use their
  -- default (see alertKinds in alertkinds.go).
  switches   TEXT NOT NULL DEFAULT '{}',
  -- Quiet hours, "HH:MM" in Lagos time; both empty = none. Alerts that are
  -- not urgent arrive silently (no sound) during these hours.
  quiet_from TEXT NOT NULL DEFAULT '',
  quiet_to   TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
