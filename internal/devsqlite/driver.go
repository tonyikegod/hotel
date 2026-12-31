//go:build devsqlite

// Package devsqlite is a deliberately small database/sql driver over the
// system libsqlite3 (cgo). It exists so the project can be built and tested
// where modernc.org/sqlite cannot be downloaded. Production builds do not
// include it; they use modernc.org/sqlite (see internal/sqlitedriver).
package devsqlite

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>
static int hms_bind_text(sqlite3_stmt *s, int i, const char *p, int n) {
	return sqlite3_bind_text(s, i, p, n, SQLITE_TRANSIENT);
}
static int hms_bind_blob(sqlite3_stmt *s, int i, const void *p, int n) {
	return sqlite3_bind_blob(s, i, p, n, SQLITE_TRANSIENT);
}
*/
import "C"

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
	"unsafe"
)

func init() { sql.Register("sqlite", Driver{}) }

// Driver implements driver.Driver.
type Driver struct{}

// Open accepts the same DSN shape the app uses with modernc.org/sqlite:
// "path?_txlock=immediate&_pragma=name(value)&_pragma=...".
func (Driver) Open(dsn string) (driver.Conn, error) {
	path, pragmas, begin := parseDSN(dsn)
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var db *C.sqlite3
	rc := C.sqlite3_open_v2(cpath, &db, C.SQLITE_OPEN_READWRITE|C.SQLITE_OPEN_CREATE|C.SQLITE_OPEN_NOMUTEX, nil)
	if rc != C.SQLITE_OK {
		err := fmt.Errorf("sqlite open %s: %s", path, C.GoString(C.sqlite3_errstr(rc)))
		if db != nil {
			C.sqlite3_close_v2(db)
		}
		return nil, err
	}
	c := &conn{db: db, begin: begin}
	for _, p := range pragmas {
		if err := c.exec("PRAGMA " + p); err != nil {
			c.Close()
			return nil, err
		}
	}
	return c, nil
}

func parseDSN(dsn string) (string, []string, string) {
	path, query, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
	var pragmas []string
	begin := "BEGIN"
	if q, err := url.ParseQuery(query); err == nil {
		for _, p := range q["_pragma"] {
			if name, val, ok := strings.Cut(p, "("); ok {
				p = name + "=" + strings.TrimSuffix(val, ")")
			}
			pragmas = append(pragmas, p)
		}
		switch strings.ToLower(q.Get("_txlock")) { // as modernc.org/sqlite
		case "immediate":
			begin = "BEGIN IMMEDIATE"
		case "exclusive":
			begin = "BEGIN EXCLUSIVE"
		}
	}
	return path, pragmas, begin
}

type conn struct {
	db    *C.sqlite3
	begin string // BEGIN, BEGIN IMMEDIATE or BEGIN EXCLUSIVE (_txlock)
}

func (c *conn) errf(rc C.int) error {
	return fmt.Errorf("sqlite: %s (code %d)", C.GoString(C.sqlite3_errmsg(c.db)), int(rc))
}

func (c *conn) exec(q string) error {
	cq := C.CString(q)
	defer C.free(unsafe.Pointer(cq))
	var errmsg *C.char
	if rc := C.sqlite3_exec(c.db, cq, nil, nil, &errmsg); rc != C.SQLITE_OK {
		msg := C.GoString(errmsg)
		C.sqlite3_free(unsafe.Pointer(errmsg))
		return fmt.Errorf("sqlite: %s (code %d)", msg, int(rc))
	}
	return nil
}

func (c *conn) Prepare(q string) (driver.Stmt, error) {
	cq := C.CString(q)
	defer C.free(unsafe.Pointer(cq))
	var s *C.sqlite3_stmt
	if rc := C.sqlite3_prepare_v2(c.db, cq, -1, &s, nil); rc != C.SQLITE_OK {
		return nil, c.errf(rc)
	}
	if s == nil {
		return nil, errors.New("sqlite: empty statement")
	}
	return &stmt{c: c, s: s}, nil
}

func (c *conn) Close() error {
	if c.db != nil {
		C.sqlite3_close_v2(c.db)
		c.db = nil
	}
	return nil
}

func (c *conn) Begin() (driver.Tx, error) {
	if err := c.exec(c.begin); err != nil {
		return nil, err
	}
	return tx{c}, nil
}

// BeginTx starts a read-only transaction without taking the write lock, as the
// real driver does.
func (c *conn) BeginTx(_ context.Context, o driver.TxOptions) (driver.Tx, error) {
	if !o.ReadOnly {
		return c.Begin()
	}
	if err := c.exec("BEGIN"); err != nil {
		return nil, err
	}
	return tx{c}, nil
}

// Exec runs whole scripts (several statements) when there are no arguments,
// which is how migrations are applied.
func (c *conn) Exec(q string, args []driver.Value) (driver.Result, error) {
	if len(args) > 0 {
		return nil, driver.ErrSkip
	}
	if err := c.exec(q); err != nil {
		return nil, err
	}
	return result{id: int64(C.sqlite3_last_insert_rowid(c.db)), n: int64(C.sqlite3_changes(c.db))}, nil
}

type tx struct{ c *conn }

func (t tx) Commit() error   { return t.c.exec("COMMIT") }
func (t tx) Rollback() error { return t.c.exec("ROLLBACK") }

type result struct{ id, n int64 }

func (r result) LastInsertId() (int64, error) { return r.id, nil }
func (r result) RowsAffected() (int64, error) { return r.n, nil }

type stmt struct {
	c *conn
	s *C.sqlite3_stmt
}

func (s *stmt) Close() error  { C.sqlite3_finalize(s.s); return nil }
func (s *stmt) NumInput() int { return int(C.sqlite3_bind_parameter_count(s.s)) }

func (s *stmt) bind(args []driver.Value) error {
	C.sqlite3_reset(s.s)
	C.sqlite3_clear_bindings(s.s)
	for i, a := range args {
		n := C.int(i + 1)
		var rc C.int
		switch v := a.(type) {
		case nil:
			rc = C.sqlite3_bind_null(s.s, n)
		case int64:
			rc = C.sqlite3_bind_int64(s.s, n, C.sqlite3_int64(v))
		case float64:
			rc = C.sqlite3_bind_double(s.s, n, C.double(v))
		case bool:
			var b int64
			if v {
				b = 1
			}
			rc = C.sqlite3_bind_int64(s.s, n, C.sqlite3_int64(b))
		case string:
			cs := C.CString(v)
			rc = C.hms_bind_text(s.s, n, cs, C.int(len(v)))
			C.free(unsafe.Pointer(cs))
		case []byte:
			if len(v) == 0 {
				rc = C.sqlite3_bind_zeroblob(s.s, n, 0)
			} else {
				rc = C.hms_bind_blob(s.s, n, unsafe.Pointer(&v[0]), C.int(len(v)))
			}
		case time.Time:
			ts := v.UTC().Format(time.RFC3339Nano)
			cs := C.CString(ts)
			rc = C.hms_bind_text(s.s, n, cs, C.int(len(ts)))
			C.free(unsafe.Pointer(cs))
		default:
			return fmt.Errorf("sqlite: unsupported argument type %T", a)
		}
		if rc != C.SQLITE_OK {
			return s.c.errf(rc)
		}
	}
	return nil
}

func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	if err := s.bind(args); err != nil {
		return nil, err
	}
	for {
		rc := C.sqlite3_step(s.s)
		if rc == C.SQLITE_DONE {
			break
		}
		if rc == C.SQLITE_ROW {
			continue
		}
		err := s.c.errf(rc)
		C.sqlite3_reset(s.s)
		return nil, err
	}
	res := result{id: int64(C.sqlite3_last_insert_rowid(s.c.db)), n: int64(C.sqlite3_changes(s.c.db))}
	C.sqlite3_reset(s.s)
	return res, nil
}

func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	if err := s.bind(args); err != nil {
		return nil, err
	}
	n := int(C.sqlite3_column_count(s.s))
	cols := make([]string, n)
	for i := range cols {
		cols[i] = C.GoString(C.sqlite3_column_name(s.s, C.int(i)))
	}
	return &rows{s: s, cols: cols}, nil
}

type rows struct {
	s    *stmt
	cols []string
	done bool
}

func (r *rows) Columns() []string { return r.cols }
func (r *rows) Close() error      { C.sqlite3_reset(r.s.s); return nil }

func (r *rows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	rc := C.sqlite3_step(r.s.s)
	if rc == C.SQLITE_DONE {
		r.done = true
		return io.EOF
	}
	if rc != C.SQLITE_ROW {
		r.done = true
		return r.s.c.errf(rc)
	}
	for i := range dest {
		ci := C.int(i)
		switch C.sqlite3_column_type(r.s.s, ci) {
		case C.SQLITE_INTEGER:
			dest[i] = int64(C.sqlite3_column_int64(r.s.s, ci))
		case C.SQLITE_FLOAT:
			dest[i] = float64(C.sqlite3_column_double(r.s.s, ci))
		case C.SQLITE3_TEXT:
			p := C.sqlite3_column_text(r.s.s, ci)
			n := C.sqlite3_column_bytes(r.s.s, ci)
			dest[i] = C.GoStringN((*C.char)(unsafe.Pointer(p)), n)
		case C.SQLITE_BLOB:
			p := C.sqlite3_column_blob(r.s.s, ci)
			n := C.sqlite3_column_bytes(r.s.s, ci)
			dest[i] = C.GoBytes(p, n)
		default:
			dest[i] = nil
		}
	}
	return nil
}
