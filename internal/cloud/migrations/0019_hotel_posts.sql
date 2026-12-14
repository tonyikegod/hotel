CREATE TABLE hotel_posts (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 tenant_id INTEGER NOT NULL REFERENCES tenants(id),
 title TEXT NOT NULL,
 body TEXT NOT NULL,
 photo_id INTEGER REFERENCES photos(id) ON DELETE SET NULL,
 photo_alt TEXT NOT NULL DEFAULT '',
 published_at TEXT NOT NULL
);
CREATE INDEX posts_by_hotel ON hotel_posts(tenant_id,id DESC);
UPDATE listings SET dirty=dirty+1;
