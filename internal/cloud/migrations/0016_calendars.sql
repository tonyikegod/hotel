CREATE TABLE calendar_exports(
 id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL REFERENCES tenants(id),room_id INTEGER NOT NULL, token_hash TEXT NOT NULL UNIQUE,updated_at TEXT NOT NULL,UNIQUE(tenant_id,room_id)
);
CREATE TABLE calendar_feeds(
 id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL REFERENCES tenants(id),room_id INTEGER NOT NULL,channel TEXT NOT NULL,url TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'Waiting',updated_at TEXT NOT NULL,UNIQUE(tenant_id,room_id,channel)
);
