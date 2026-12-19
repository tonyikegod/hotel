package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
)

// Queries are never cut off inside the driver (T91).
//
// modernc.org/sqlite stops a query whose request has gone away, and in some
// moments then forgets to close it. The connection goes back to the pool with
// a read still open, and from the next write by anyone else on, every write on
// it fails with "database is locked (517)" until the program is restarted.
//
// So the driver isn't told that a request was cancelled. database/sql is: it
// closes the rows and rolls the transaction back itself, in order, when the
// call that is running has returned. Our queries are short, so nothing waits.

type connector struct {
	d    driver.Driver
	name string
}

func openSteady(name string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "") // opens nothing yet; only to reach the driver
	if err != nil {
		return nil, err
	}
	d := db.Driver()
	db.Close()
	return sql.OpenDB(connector{d, name}), nil
}

func (c connector) Driver() driver.Driver { return c.d }

func (c connector) Connect(context.Context) (driver.Conn, error) {
	in, err := c.d.Open(c.name)
	if err != nil {
		return nil, err
	}
	return &steadyConn{in}, nil
}

type steadyConn struct{ driver.Conn }

func (c *steadyConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	if b, ok := c.Conn.(driver.ConnBeginTx); ok {
		return b.BeginTx(context.WithoutCancel(ctx), o)
	}
	if o.ReadOnly || o.Isolation != 0 {
		return nil, errors.New("the driver has no transaction options")
	}
	return c.Conn.Begin()
}

func (c *steadyConn) QueryContext(ctx context.Context, q string, a []driver.NamedValue) (driver.Rows, error) {
	if x, ok := c.Conn.(driver.QueryerContext); ok {
		return x.QueryContext(context.WithoutCancel(ctx), q, a)
	}
	return nil, driver.ErrSkip
}

func (c *steadyConn) ExecContext(ctx context.Context, q string, a []driver.NamedValue) (driver.Result, error) {
	if x, ok := c.Conn.(driver.ExecerContext); ok {
		return x.ExecContext(context.WithoutCancel(ctx), q, a)
	}
	// The driver we test with where the real one can't be fetched.
	if x, ok := c.Conn.(interface {
		Exec(string, []driver.Value) (driver.Result, error)
	}); ok {
		v, err := plain(a)
		if err != nil {
			return nil, err
		}
		return x.Exec(q, v)
	}
	return nil, driver.ErrSkip
}

func (c *steadyConn) PrepareContext(ctx context.Context, q string) (driver.Stmt, error) {
	var s driver.Stmt
	var err error
	if x, ok := c.Conn.(driver.ConnPrepareContext); ok {
		s, err = x.PrepareContext(context.WithoutCancel(ctx), q)
	} else {
		s, err = c.Conn.Prepare(q)
	}
	if err != nil {
		return nil, err
	}
	return &steadyStmt{s}, nil
}

func (c *steadyConn) Prepare(q string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), q)
}

func (c *steadyConn) Ping(ctx context.Context) error {
	if x, ok := c.Conn.(driver.Pinger); ok {
		return x.Ping(context.WithoutCancel(ctx))
	}
	return nil
}

func (c *steadyConn) ResetSession(ctx context.Context) error {
	if x, ok := c.Conn.(driver.SessionResetter); ok {
		return x.ResetSession(context.WithoutCancel(ctx))
	}
	return nil
}

func (c *steadyConn) IsValid() bool {
	if x, ok := c.Conn.(driver.Validator); ok {
		return x.IsValid()
	}
	return true
}

func (c *steadyConn) CheckNamedValue(v *driver.NamedValue) error {
	if x, ok := c.Conn.(driver.NamedValueChecker); ok {
		return x.CheckNamedValue(v)
	}
	return driver.ErrSkip
}

type steadyStmt struct{ driver.Stmt }

func (s *steadyStmt) QueryContext(ctx context.Context, a []driver.NamedValue) (driver.Rows, error) {
	if x, ok := s.Stmt.(driver.StmtQueryContext); ok {
		return x.QueryContext(context.WithoutCancel(ctx), a)
	}
	v, err := plain(a)
	if err != nil {
		return nil, err
	}
	return s.Stmt.Query(v)
}

func (s *steadyStmt) ExecContext(ctx context.Context, a []driver.NamedValue) (driver.Result, error) {
	if x, ok := s.Stmt.(driver.StmtExecContext); ok {
		return x.ExecContext(context.WithoutCancel(ctx), a)
	}
	v, err := plain(a)
	if err != nil {
		return nil, err
	}
	return s.Stmt.Exec(v)
}

func plain(a []driver.NamedValue) ([]driver.Value, error) {
	out := make([]driver.Value, len(a))
	for i, v := range a {
		if v.Name != "" {
			return nil, errors.New("the driver has no named values")
		}
		out[i] = v.Value
	}
	return out, nil
}
