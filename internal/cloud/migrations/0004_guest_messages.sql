-- Booking confirmations to guests (SMS/email), on unless the owner turns them off.
ALTER TABLE tenants ADD COLUMN notify_guests INTEGER NOT NULL DEFAULT 1;
