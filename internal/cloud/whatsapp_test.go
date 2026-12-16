package cloud

import (
	"hms/internal/store"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestWhatsAppUpgrade(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	old := fstest.MapFS{}
	all, _ := fs.Sub(migrationsFS, "migrations")
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0015" {
			b, _ := fs.ReadFile(all, n)
			old[n] = &fstest.MapFile{Data: b}
		}
	}
	if err := store.Migrate(db, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO tenants(slug,name,mode,created_at) VALUES('sample','Sample','edge','x')"); err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db, all); err != nil {
		t.Fatal(err)
	}
	var on bool
	if err := db.QueryRow("SELECT whatsapp FROM tenants WHERE slug='sample'").Scan(&on); err != nil || on {
		t.Fatal(err, on)
	}
	if msg := fitBest(strings.Repeat("₦", 180), "{hotel}: booking BK-123456 confirmed."); len(msg) > 160 || !strings.Contains(msg, "BK-123456") {
		t.Fatal(msg)
	}
}
