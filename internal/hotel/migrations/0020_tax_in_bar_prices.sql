-- A tax whose amount is already inside bar and restaurant prices (VAT on
-- drinks, say). It is not added again on bar items charged to a room, and
-- the tax report shows how much of it the bar and restaurant sales contain.
ALTER TABLE taxes ADD COLUMN in_bar_prices INTEGER NOT NULL DEFAULT 0;
