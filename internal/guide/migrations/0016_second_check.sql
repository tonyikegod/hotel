-- A second person checks each building pin (Agent D, D5): agree, dispute or
-- can't tell. One line per pin and person; the person who approved a pin
-- can't check it. A moved or re-approved pin is a new pin, so its checks
-- start again. Nothing here changes the pin or the public page.
CREATE TABLE pin_checks (
  pin_id     INTEGER NOT NULL REFERENCES pins(id),
  hotel_id   INTEGER NOT NULL REFERENCES hotels(id),
  who        TEXT NOT NULL,
  verdict    TEXT NOT NULL CHECK (verdict IN ('agree','dispute','unsure')),
  note       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (pin_id, who)
);
CREATE INDEX pin_checks_hotel ON pin_checks (hotel_id);
