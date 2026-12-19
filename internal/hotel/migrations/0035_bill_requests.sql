-- A payment sent twice (the network dropped, so someone tapped again) is
-- recorded once (T87). Each try carries the same request_id. It only matters
-- for the minutes after, so it is not copied to the VPS.
ALTER TABLE folio_lines ADD COLUMN request_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX folio_lines_request ON folio_lines (request_id) WHERE request_id != '';
