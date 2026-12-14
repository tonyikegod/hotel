package store

import (
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A transaction that reads and then writes must wait for another writer,
// not fail. With SQLite's default BEGIN (deferred), the transaction only
// takes a read lock at first; if any other connection commits a write
// before it writes, SQLite refuses at once with "database is locked",
// without waiting for busy_timeout. The load test (T02) hit this when 200
// hotels paired while others were being seen online.
func TestReadThenWriteWaitsForOtherWriters(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER); INSERT INTO t VALUES (1, 0), (2, 0)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(`SELECT n FROM t WHERE id = 1`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	// Meanwhile another part of the program writes on its own connection.
	var wg sync.WaitGroup
	var otherErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, otherErr = db.Exec(`UPDATE t SET n = n + 1 WHERE id = 2`)
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := tx.Exec(`UPDATE t SET n = ? WHERE id = 1`, n+1); err != nil {
		t.Fatalf("the transaction's write: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if otherErr != nil {
		t.Fatalf("the other write: %v", otherErr)
	}
	var a, b int
	db.QueryRow(`SELECT (SELECT n FROM t WHERE id = 1), (SELECT n FROM t WHERE id = 2)`).Scan(&a, &b)
	if a != 1 || b != 1 {
		t.Fatalf("got %d and %d, want 1 and 1", a, b)
	}
}

// The VPS's lighter way of opening a hotel's copy (T61) leaves every safety
// setting as it was: a payment or booking is as durable as before.
func TestOneOfManyKeepsDurability(t *testing.T) {
	for name, open := range map[string]func(string) (*sql.DB, error){"Open": Open, "OpenOneOfMany": OpenOneOfMany} {
		db, err := open(filepath.Join(t.TempDir(), "h.db"))
		if err != nil {
			t.Fatal(err)
		}
		var journal string
		var sync, fk, cache int
		db.QueryRow("PRAGMA journal_mode").Scan(&journal)
		db.QueryRow("PRAGMA synchronous").Scan(&sync)
		db.QueryRow("PRAGMA foreign_keys").Scan(&fk)
		db.QueryRow("PRAGMA cache_size").Scan(&cache)
		if journal != "wal" || sync != 2 || fk != 1 || cache != -2000 {
			t.Fatalf("%s: journal %s, synchronous %d, foreign keys %d, cache %d", name, journal, sync, fk, cache)
		}
		db.Close()
	}
}
