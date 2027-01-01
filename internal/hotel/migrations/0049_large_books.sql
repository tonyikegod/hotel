-- Two reports were too slow on very large books (T241).
--
-- Who is late: one index holds every approved record by account, with all the
-- report needs, so the records needn't be opened.
CREATE INDEX party_docs_ages ON party_docs (party_id, kind, disputed, date, due_date, kobo) WHERE status = 'approved';
-- The same records by day, for the accounts beside them in the books.
CREATE INDEX party_docs_days ON party_docs (date, kind, account, party_id, booking_id, expense_id, kobo, held_kobo) WHERE status = 'approved';

-- What the store held at some movement, as it was worked out then, so a
-- report goes on from there instead of from the signed count. These are only
-- notes to save time: they stay on this computer, can be deleted at any
-- moment, and go by themselves as soon as anything they were worked out from
-- changes, whoever changes it.
CREATE TABLE stock_marks (
  id         INTEGER PRIMARY KEY,
  rules      INTEGER NOT NULL,              -- the way of working it out (stockmarks.go)
  opening_id INTEGER NOT NULL,              -- the signed count it started from
  from_utc   TEXT    NOT NULL DEFAULT '',   -- the first day of the report it is half way through; '': none
  last_id    INTEGER NOT NULL,              -- the last stock_journal row it includes
  max_date   TEXT    NOT NULL,              -- the latest time among those rows
  moves      INTEGER NOT NULL,
  state      BLOB    NOT NULL,
  UNIQUE (from_utc, opening_id, last_id)
);
CREATE TABLE stock_marks_changed (id INTEGER PRIMARY KEY CHECK (id = 1), n INTEGER NOT NULL);
INSERT INTO stock_marks_changed VALUES (1, 0);

CREATE TRIGGER stock_marks_cost_new AFTER INSERT ON stock_costs BEGIN
  DELETE FROM stock_marks WHERE last_id >= NEW.journal_id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_cost AFTER UPDATE ON stock_costs BEGIN
  DELETE FROM stock_marks WHERE last_id >= min(OLD.journal_id, NEW.journal_id); UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_cost_gone AFTER DELETE ON stock_costs BEGIN
  DELETE FROM stock_marks WHERE last_id >= OLD.journal_id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_move_late AFTER INSERT ON stock_journal WHEN EXISTS (SELECT 1 FROM stock_journal WHERE id > NEW.id) BEGIN
  DELETE FROM stock_marks WHERE last_id >= NEW.id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_move AFTER UPDATE ON stock_journal BEGIN
  DELETE FROM stock_marks WHERE last_id >= min(OLD.id, NEW.id); UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_move_gone AFTER DELETE ON stock_journal BEGIN
  DELETE FROM stock_marks WHERE last_id >= OLD.id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_count_new AFTER INSERT ON stock_openings BEGIN
  DELETE FROM stock_marks WHERE opening_id = NEW.id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_count AFTER UPDATE ON stock_openings BEGIN
  DELETE FROM stock_marks WHERE opening_id IN (OLD.id, NEW.id); UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_count_gone AFTER DELETE ON stock_openings BEGIN
  DELETE FROM stock_marks WHERE opening_id = OLD.id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_line_new AFTER INSERT ON stock_opening_lines BEGIN
  DELETE FROM stock_marks WHERE opening_id = NEW.opening_id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_line AFTER UPDATE ON stock_opening_lines BEGIN
  DELETE FROM stock_marks WHERE opening_id IN (OLD.opening_id, NEW.opening_id); UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_line_gone AFTER DELETE ON stock_opening_lines BEGIN
  DELETE FROM stock_marks WHERE opening_id = OLD.opening_id; UPDATE stock_marks_changed SET n = n + 1; END;
CREATE TRIGGER stock_marks_order AFTER UPDATE ON orders WHEN OLD.outlet_id != NEW.outlet_id OR OLD.ref != NEW.ref BEGIN
  DELETE FROM stock_marks WHERE from_utc != ''; UPDATE stock_marks_changed SET n = n + 1; END;
