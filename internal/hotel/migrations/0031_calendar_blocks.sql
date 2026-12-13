CREATE TABLE room_blocks(
 id INTEGER PRIMARY KEY AUTOINCREMENT, room_id INTEGER NOT NULL REFERENCES rooms(id),
 feed_id INTEGER NOT NULL, uid TEXT NOT NULL, channel TEXT NOT NULL,
 check_in TEXT NOT NULL, check_out TEXT NOT NULL, updated_at TEXT NOT NULL,
 UNIQUE(feed_id,uid)
);
CREATE INDEX blocks_by_room ON room_blocks(room_id,check_out,check_in);
