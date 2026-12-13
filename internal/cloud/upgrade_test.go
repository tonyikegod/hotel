package cloud

import (
	"context"
	"hms/internal/auth"
	"hms/internal/store"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestOwnerUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "control.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	files, _ := fs.Glob(migrationsFS, "migrations/000*.sql")
	for _, file := range files {
		b, _ := migrationsFS.ReadFile(file)
		old[filepath.Base(file)] = &fstest.MapFile{Data: b}
	}
	if e = store.Migrate(db, old); e != nil {
		t.Fatal(e)
	}
	hash, _ := auth.HashPassword("original-password")
	if _, e = db.Exec(`INSERT INTO tenants(slug,name,mode,created_at) VALUES('prior','Prior','edge','')`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO owners(tenant_id,email,pass_hash,created_at) VALUES(1,'prior@example.org',?,'')`, hash); e != nil {
		t.Fatal(e)
	}
	db.Close()
	c, e := openControl(path)
	if e != nil {
		t.Fatal(e)
	}
	defer c.close()
	if _, tid, _, e := c.CheckOwner(context.Background(), "prior@example.org", "original-password"); e != nil || tid != 1 {
		t.Fatal(tid, e)
	}
}
