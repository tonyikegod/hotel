-- Which cash shift a payment belongs to, written down when the money is
-- taken instead of worked out from the time (T198). Two things in the same
-- second, or a clock put right, can no longer move a payment between shifts.
--
-- shift_id 0: no shift was open, or the payment is from before this. Old
-- payments are not given a shift now: their times can't prove it.
ALTER TABLE folio_lines    ADD COLUMN shift_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE order_payments ADD COLUMN shift_id INTEGER NOT NULL DEFAULT 0;
-- void_late 1: voided after its shift was closed and the cash was counted.
ALTER TABLE folio_lines    ADD COLUMN void_late INTEGER NOT NULL DEFAULT 0;
-- exact 1: every payment of this shift carries its number.
ALTER TABLE shifts         ADD COLUMN exact INTEGER NOT NULL DEFAULT 0;
CREATE INDEX folio_lines_shift    ON folio_lines (shift_id) WHERE shift_id != 0;
CREATE INDEX order_payments_shift ON order_payments (shift_id) WHERE shift_id != 0;

-- The shift of a payment is settled when it is taken.
CREATE TRIGGER folio_lines_shift_kept BEFORE UPDATE OF shift_id ON folio_lines WHEN OLD.shift_id != 0 AND NEW.shift_id != OLD.shift_id
BEGIN SELECT RAISE(ABORT, 'a payment stays in its shift'); END;
CREATE TRIGGER order_payments_shift_kept BEFORE UPDATE OF shift_id ON order_payments WHEN OLD.shift_id != 0 AND NEW.shift_id != OLD.shift_id
BEGIN SELECT RAISE(ABORT, 'a payment stays in its shift'); END;
