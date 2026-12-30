-- Help with a booking (T188): a guest asks from their private booking page,
-- the hotel answers from the owner dashboard, and ghms.ng support steps in
-- when the guest asks because the hotel hasn't answered in time.
--
-- A request says what was asked and answered. It never moves money, changes
-- a booking or stands for a refund: those stay in the hotel's own records.
CREATE TABLE guest_help (
  id          INTEGER PRIMARY KEY,
  code        TEXT    NOT NULL UNIQUE,            -- what the guest quotes: HR-7K2MPX
  tenant_id   INTEGER NOT NULL REFERENCES tenants(id),
  booking_ref TEXT    NOT NULL,
  about       TEXT    NOT NULL CHECK (about IN ('arrival','change','payment','refund','room','access','other')),
  status      TEXT    NOT NULL CHECK (status IN ('waiting_hotel','looking','waiting_guest','resolved','closed')),
  platform    INTEGER NOT NULL DEFAULT 0,         -- 1: the guest asked ghms.ng to look too
  rev         INTEGER NOT NULL DEFAULT 1,         -- goes up with every change; an old screen is refused
  due_at      TEXT    NOT NULL DEFAULT '',        -- when the hotel should have answered; '' when it's not their turn
  told_at     TEXT    NOT NULL DEFAULT '',        -- the guest was last sent "you have an answer"
  seen_at     TEXT    NOT NULL DEFAULT '',        -- the guest last opened the page
  created_at  TEXT    NOT NULL,
  updated_at  TEXT    NOT NULL
);
CREATE INDEX guest_help_hotel   ON guest_help (tenant_id, status, due_at);
CREATE INDEX guest_help_booking ON guest_help (tenant_id, booking_ref);
CREATE INDEX guest_help_ghms    ON guest_help (status, due_at) WHERE platform = 1;

-- Everything said and done, only ever added to. private: a note the guest
-- never sees. once: the form's own number, so a double tap is one message.
CREATE TABLE guest_help_log (
  id         INTEGER PRIMARY KEY,
  help_id    INTEGER NOT NULL REFERENCES guest_help(id),
  who        TEXT    NOT NULL CHECK (who IN ('guest','hotel','ghms')),
  did        TEXT    NOT NULL CHECK (did IN ('asked','wrote','note','looking','resolved','solved','ghms_asked')),
  by_name    TEXT    NOT NULL DEFAULT '',          -- the ghms.ng admin's email; never shown to guest or hotel
  words      TEXT    NOT NULL DEFAULT '',
  private    INTEGER NOT NULL DEFAULT 0,
  once       TEXT    NOT NULL,
  created_at TEXT    NOT NULL,
  UNIQUE (help_id, once)
);
