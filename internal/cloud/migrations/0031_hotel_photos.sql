-- Photos of the hotel itself (T121): the building, the lobby, the pool. They
-- come with the sign-up or from the dashboard, and open the gallery on the
-- hotel's page. SQLite can't change a CHECK, so the table is made again.
CREATE TABLE photos_new (
  id           INTEGER PRIMARY KEY,
  tenant_id    INTEGER NOT NULL REFERENCES tenants(id),
  kind         TEXT    NOT NULL CHECK (kind IN ('cover', 'room', 'hotel')),
  room_type_id INTEGER NOT NULL DEFAULT 0,
  file         TEXT    NOT NULL UNIQUE,
  width        INTEGER NOT NULL,
  height       INTEGER NOT NULL,
  bytes        INTEGER NOT NULL,
  created_at   TEXT    NOT NULL
);
INSERT INTO photos_new (id, tenant_id, kind, room_type_id, file, width, height, bytes, created_at)
  SELECT id, tenant_id, kind, room_type_id, file, width, height, bytes, created_at FROM photos;
DROP TABLE photos;
ALTER TABLE photos_new RENAME TO photos;
CREATE INDEX photos_tenant ON photos (tenant_id, kind, room_type_id, id);
CREATE TRIGGER listing_photo AFTER INSERT ON photos BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
CREATE TRIGGER listing_photo_deleted AFTER DELETE ON photos BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=old.tenant_id; END;
