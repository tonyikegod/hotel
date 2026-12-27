-- The Pin desk (T145): who is placing which hotel now, so two people never
-- work on the same one, and which were left because nobody could find them.
CREATE TABLE pin_desk (
  hotel_id  INTEGER PRIMARY KEY REFERENCES hotels(id),
  who       TEXT NOT NULL,
  until     TEXT NOT NULL,             -- it goes back in line after this
  left_as   TEXT NOT NULL DEFAULT '',  -- why it was left: not_found, address, closed
  left_at   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX pin_desk_who ON pin_desk (who, until);
