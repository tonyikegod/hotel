-- T137: hospitality jobs on ghms.ng.
-- job_ads: jobs a registered hotel advertises from its owner dashboard.
CREATE TABLE job_ads (
  id             INTEGER PRIMARY KEY,
  tenant_id      INTEGER NOT NULL REFERENCES tenants(id),
  title          TEXT    NOT NULL,
  role           TEXT    NOT NULL,
  kind           TEXT    NOT NULL DEFAULT 'full_time',
  state          TEXT    NOT NULL,
  town           TEXT    NOT NULL,
  area           TEXT    NOT NULL DEFAULT '',
  pay_min_kobo   INTEGER NOT NULL DEFAULT 0, -- a month; 0 means not given
  pay_max_kobo   INTEGER NOT NULL DEFAULT 0,
  details        TEXT    NOT NULL DEFAULT '',
  phone          TEXT    NOT NULL DEFAULT '', -- the number applicants may call, +234…
  closes_on      TEXT    NOT NULL,            -- YYYY-MM-DD, the last day it shows
  open           INTEGER NOT NULL DEFAULT 1,
  removed_reason TEXT    NOT NULL DEFAULT '', -- taken down by a super admin
  removed_by     TEXT    NOT NULL DEFAULT '',
  created_at     TEXT    NOT NULL,
  updated_at     TEXT    NOT NULL
);
CREATE INDEX job_ads_live ON job_ads(open, closes_on, state);
CREATE INDEX job_ads_tenant ON job_ads(tenant_id, id);

-- job_applications: what someone sent when applying. Only that hotel sees it.
CREATE TABLE job_applications (
  id         INTEGER PRIMARY KEY,
  job_id     INTEGER NOT NULL REFERENCES job_ads(id) ON DELETE CASCADE,
  tenant_id  INTEGER NOT NULL REFERENCES tenants(id),
  name       TEXT    NOT NULL,
  phone      TEXT    NOT NULL,
  town       TEXT    NOT NULL DEFAULT '',
  note       TEXT    NOT NULL DEFAULT '',
  seen_at    TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL
);
CREATE INDEX job_applications_tenant ON job_applications(tenant_id, id);
CREATE UNIQUE INDEX job_applications_once ON job_applications(job_id, phone);

-- job_seekers: people looking for work. The public sees the name, the work
-- wanted and the place; only registered hotels see the phone.
CREATE TABLE job_seekers (
  id             INTEGER PRIMARY KEY,
  name           TEXT    NOT NULL,
  phone          TEXT    NOT NULL,
  role           TEXT    NOT NULL,
  state          TEXT    NOT NULL,
  town           TEXT    NOT NULL,
  details        TEXT    NOT NULL DEFAULT '',
  expires_on     TEXT    NOT NULL, -- YYYY-MM-DD; removed after this
  removed_reason TEXT    NOT NULL DEFAULT '',
  removed_by     TEXT    NOT NULL DEFAULT '',
  created_at     TEXT    NOT NULL,
  updated_at     TEXT    NOT NULL
);
CREATE UNIQUE INDEX job_seekers_phone ON job_seekers(phone);
CREATE INDEX job_seekers_live ON job_seekers(expires_on, state, role);

-- job_codes: SMS codes a job seeker types to post or remove their details.
CREATE TABLE job_codes (
  id         INTEGER PRIMARY KEY,
  phone      TEXT    NOT NULL,
  purpose    TEXT    NOT NULL, -- post or remove
  code_hash  TEXT    NOT NULL,
  payload    TEXT    NOT NULL DEFAULT '', -- the post waiting for its code (JSON)
  tries      INTEGER NOT NULL DEFAULT 0,
  used       INTEGER NOT NULL DEFAULT 0,
  ip         TEXT    NOT NULL DEFAULT '',
  created_at TEXT    NOT NULL,
  expires_at TEXT    NOT NULL
);
CREATE INDEX job_codes_phone ON job_codes(phone, created_at);
