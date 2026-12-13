-- Expenses (T20): money the hotel spends (diesel, salaries, repairs,
-- supplies...), for the expense report and the monthly profit view. A
-- mistake is voided with a reason, never deleted, as bill lines are.
CREATE TABLE expenses (
  id           INTEGER PRIMARY KEY,
  date         TEXT    NOT NULL,                 -- hotel-local day the money was spent
  category     TEXT    NOT NULL,
  description  TEXT    NOT NULL DEFAULT '',
  amount_kobo  INTEGER NOT NULL CHECK (amount_kobo > 0),
  method       TEXT    NOT NULL DEFAULT 'cash',  -- cash | pos | transfer | other
  paid_by      TEXT    NOT NULL DEFAULT '',      -- who paid, or from which purse
  receipt_ref  TEXT    NOT NULL DEFAULT '',
  voided       INTEGER NOT NULL DEFAULT 0,
  void_reason  TEXT    NOT NULL DEFAULT '',
  staff_id     INTEGER NOT NULL DEFAULT 0,       -- who recorded it
  staff_name   TEXT    NOT NULL DEFAULT '',
  created_at   TEXT    NOT NULL,
  updated_at   TEXT    NOT NULL
);
CREATE INDEX expenses_date ON expenses (date);
