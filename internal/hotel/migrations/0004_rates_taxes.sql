-- Friday and Saturday nights can cost more. 0 = same as the normal rate.
ALTER TABLE room_types ADD COLUMN weekend_rate_kobo INTEGER NOT NULL DEFAULT 0;

-- Seasons change prices for nights from start_date to end_date (inclusive):
-- either a fixed nightly rate, or a percentage up or down.
CREATE TABLE seasons (
  id           INTEGER PRIMARY KEY,
  name         TEXT    NOT NULL,
  start_date   TEXT    NOT NULL,
  end_date     TEXT    NOT NULL,
  room_type_id INTEGER REFERENCES room_types(id),  -- NULL = every room type
  rate_kobo    INTEGER NOT NULL DEFAULT 0,          -- fixed rate, or 0 to use adjust_pct
  adjust_pct   INTEGER NOT NULL DEFAULT 0,          -- +20 = 20% more, -10 = 10% less
  active       INTEGER NOT NULL DEFAULT 1,
  updated_at   TEXT    NOT NULL,
  CHECK (end_date >= start_date)
);

-- Taxes and charges added to bills, e.g. VAT 7.5% (750 basis points) and
-- service charge 10%. applies_to: rooms = room charge only; all = room + extras.
CREATE TABLE taxes (
  id         INTEGER PRIMARY KEY,
  name       TEXT    NOT NULL,
  rate_bp    INTEGER NOT NULL CHECK (rate_bp >= 0 AND rate_bp <= 10000),
  applies_to TEXT    NOT NULL CHECK (applies_to IN ('rooms','all')),
  active     INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT    NOT NULL
);
