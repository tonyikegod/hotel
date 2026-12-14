// Package store opens SQLite databases with settings that suit both a hotel
// PC (sudden power cuts) and the VPS (many small per-hotel files).
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	_ "hms/internal/sqlitedriver"
)

// Pragmas applied to every connection.
//   - WAL lets readers run while one writer commits.
//   - synchronous=FULL makes every commit durable even if power is cut a
//     millisecond later. Bookings and payments are worth the tiny cost.
//   - A small page cache keeps memory flat with hundreds of hotel files open.
//   - Transactions start with BEGIN IMMEDIATE (_txlock), taking the write
//     lock at once. With the default BEGIN, a transaction that reads and
//     then writes fails straight away with "database is locked" if another
//     connection wrote in between, instead of waiting for busy_timeout
//     (TestReadThenWriteWaitsForOtherWriters; found by the T02 load test).
const pragmas = "?_txlock=immediate" +
	"&_pragma=busy_timeout(10000)" +
	"&_pragma=foreign_keys(1)" +
	"&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(FULL)" +
	"&_pragma=cache_size(-2000)"

// Open opens (creating if needed) the SQLite file at path.
func Open(path string) (*sql.DB, error) { return open(path, 2) }

// OpenOneOfMany is Open for a database that is one of hundreds kept open
// together: the VPS's copies of each hotel. It keeps one idle connection
// instead of two, because each connection holds its own page cache (T61:
// about 10 MB less memory with 200 hotels, rule 13). The settings that make
// writes safe are the same as Open's.
func OpenOneOfMany(path string) (*sql.DB, error) { return open(path, 1) }

func open(path string, idle int) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+pragmas)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(idle)
	// Idle hotels release their connections, so 200+ files stay cheap.
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return db, nil
}

// Migrate applies every *.sql file in fsys once, in file-name order.
func Migrate(db *sql.DB, fsys fs.FS) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		name TEXT PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		var one int
		err := db.QueryRow(`SELECT 1 FROM schema_migrations WHERE name = ?`, name).Scan(&one)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
