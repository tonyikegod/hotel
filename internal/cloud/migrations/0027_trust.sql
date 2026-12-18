-- Messages, demo requests and reports get an answer (T84).
ALTER TABLE enquiries ADD COLUMN done_at TEXT NOT NULL DEFAULT '';
ALTER TABLE enquiries ADD COLUMN done_by TEXT NOT NULL DEFAULT '';
ALTER TABLE enquiries ADD COLUMN note TEXT NOT NULL DEFAULT '';
CREATE INDEX enquiries_open ON enquiries (id) WHERE done_at = '';

-- A guest asks to cancel from their receipt. Only the hotel cancels: the room
-- stays theirs until staff do it at the front desk.
ALTER TABLE receipts ADD COLUMN cancel_asked_at TEXT NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN cancel_why TEXT NOT NULL DEFAULT '';
ALTER TABLE receipts ADD COLUMN cancel_seen_at TEXT NOT NULL DEFAULT '';
CREATE INDEX receipts_cancel ON receipts (tenant_id, cancel_asked_at) WHERE cancel_asked_at != '' AND cancel_seen_at = '';
