// Package store opens SQLite databases with settings that suit both a hotel
// PC (sudden power cuts) and the VPS (many small per-hotel files).
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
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
const pragmas = basePragmas + "&_pragma=cache_size(-2000)"

// smallPragmas is for the VPS, where hundreds of hotels are open at once and
// each is small (T104). The system keeps the same pages in memory of its own,
// which it can take back when it needs to; this cache it can't. 100 KB is what
// one page of a guest's or a front desk's needs (T241).
const smallPragmas = basePragmas + "&_pragma=cache_size(-100)"

const basePragmas = "?_txlock=immediate" +
	"&_pragma=busy_timeout(10000)" +
	"&_pragma=foreign_keys(1)" +
	"&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(FULL)"

// Open opens (creating if needed) the SQLite file at path.
func Open(path string) (*sql.DB, error) { return open(path+pragmas, path) }

// OpenSmall is Open with a smaller page cache.
func OpenSmall(path string) (*sql.DB, error) { return open(path+smallPragmas, path) }

// Count writes down how many rows share each value of an index. Without it
// SQLite guesses which way round to do a search: it took "not registered yet"
// for a handful of hotels when it was nearly all of them, and one console
// screen needed seconds instead of milliseconds (T155). It looks at no more
// than about 1,000 rows of each index, so it takes a moment even when large.
func Count(ctx context.Context, db *sql.DB) error {
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.ExecContext(ctx, `PRAGMA analysis_limit=1000`); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, `ANALYZE`)
	return err
}

// Busy says whether err means someone else was writing for longer than
// busy_timeout: nothing was changed, and trying again is safe.
func Busy(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "database is locked") || strings.Contains(err.Error(), "SQLITE_BUSY"))
}

func open(dsn, path string) (*sql.DB, error) {
	db, err := openSteady(dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(2)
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
