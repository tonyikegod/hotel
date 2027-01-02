package hotel

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"

	"hms/internal/auth"
	"hms/internal/store"
)

// MetaRestoring is "1" from the moment a replacement computer is connected
// until the hotel's records are on it.
const MetaRestoring = "restoring"

// HasRecords says whether this database has been used: Restore would refuse it.
func (h *Hotel) HasRecords(ctx context.Context) (bool, error) {
	var n int
	err := h.db.QueryRowContext(ctx, usedQuery).Scan(&n)
	return n > 0, err
}

const usedQuery = `SELECT (SELECT COUNT(*) FROM room_types) + (SELECT COUNT(*) FROM bookings) + (SELECT COUNT(*) FROM changes)`

// GiveAdminPassword gives an active admin this password after a restore, and
// says who they are: the one called "admin", or else the first. Passwords
// stay at the hotel (rule 5), so nobody's came with the records.
func (h *Hotel) GiveAdminPassword(ctx context.Context, password string) (string, error) {
	var id int64
	var name string
	err := h.db.QueryRowContext(ctx, `SELECT id, username FROM staff WHERE role = 'admin' AND active = 1
		ORDER BY username = 'admin' DESC, id LIMIT 1`).Scan(&id, &name)
	if err != nil || password == "" {
		return name, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", invalid("%s", err.Error())
	}
	return name, h.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE staff SET pass_hash = ?, failed_logins = 0, locked_until = '', password_changed_at = ? WHERE id = ?`, hash, ts(h.now()), id)
		return err
	})
}

// Found is what a data folder holds, for the setup program.
type Found struct {
	Exists    bool
	Linked    bool   // connected to the platform
	Restoring bool   // connected, but the records are still to come
	Hotel     string // its name
	Staff     int
	ShiftOpen bool
	Newer     bool // written by a newer version of the program than this one
}

// Whole says whether a hotel's database can be read from end to end. It
// changes nothing, and the program may be running on it.
func Whole(ctx context.Context, path string) error {
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	var said string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&said); err != nil {
		return err
	}
	if said != "ok" {
		return errors.New("the records are damaged: " + said)
	}
	return nil
}

// Look reads a hotel database without changing it: it may belong to an older
// or newer version, which may be running.
func Look(ctx context.Context, path string) (Found, error) {
	var f Found
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return f, nil
	} else if err != nil {
		return f, err
	}
	f.Exists = true
	db, err := store.Open(path)
	if err != nil {
		return f, err
	}
	defer db.Close()
	meta := func(key string) (v string, err error) {
		if err = db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v); errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		return
	}
	token, err := meta("edge_token")
	if err != nil {
		return f, err
	}
	half, err := meta(MetaRestoring)
	if err != nil {
		return f, err
	}
	if f.Hotel, err = meta("tenant_name"); err != nil {
		return f, err
	}
	f.Linked, f.Restoring = token != "", half != ""
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM staff`).Scan(&f.Staff); err != nil {
		return f, err
	}
	// Cash shifts came in a later version than the first.
	db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM shifts WHERE closed_at = '')`).Scan(&f.ShiftOpen)
	rows, err := db.QueryContext(ctx, `SELECT name FROM schema_migrations`)
	if err != nil {
		return f, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return f, err
		}
		if _, err := fs.Stat(migrationsFS, "migrations/"+name); err != nil {
			f.Newer = true
		}
	}
	return f, rows.Err()
}
