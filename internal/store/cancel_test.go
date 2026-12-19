package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A phone or a hotel PC that goes away in the middle of a request cancels the
// queries made for it. That must leave the connection as it was: seen in T89,
// a query cancelled at the wrong moment stayed open, and every later write on
// its connection failed with "database is locked (517)", so a payment was
// never written down.
func TestCancelledQueriesLeaveNothingOpen(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE t (id INTEGER PRIMARY KEY, n INTEGER NOT NULL, s TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if _, err := db.Exec(`INSERT INTO t(n,s) VALUES(?,?)`, i, fmt.Sprint("row ", i)); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1500; i++ {
				ctx, cancel := context.WithCancel(context.Background())
				go func() {
					time.Sleep(time.Duration(i%150) * time.Microsecond)
					cancel()
				}()
				var s string
				switch i % 3 {
				case 0:
					db.QueryRowContext(ctx, `SELECT s FROM t WHERE n>=? ORDER BY s`, i%300).Scan(&s)
				case 1:
					if rows, err := db.QueryContext(ctx, `SELECT s FROM t`); err == nil {
						for rows.Next() {
							rows.Scan(&s)
						}
						rows.Close()
					}
				case 2:
					if tx, err := db.BeginTx(ctx, nil); err == nil {
						tx.ExecContext(ctx, `UPDATE t SET n=n+1 WHERE id=?`, i%300)
						tx.QueryRow(`SELECT s FROM t WHERE id=?`, i%300).Scan(&s)
						tx.Rollback()
					}
				}
				cancel()
			}
		}()
	}
	wg.Wait()
	// Each connection is used in turn; a write in between makes an old read stale.
	failed := 0
	var first error
	for i := 0; i < 400 && failed == 0; i++ {
		var g sync.WaitGroup
		errs := make([]error, 8)
		for k := range errs {
			g.Add(1)
			go func() {
				defer g.Done()
				_, errs[k] = db.Exec(`UPDATE t SET n=n+1 WHERE id=?`, k+1)
			}()
		}
		g.Wait()
		for _, err := range errs {
			if err != nil {
				failed++
				first = err
			}
		}
	}
	if failed > 0 {
		t.Fatalf("%d writes failed after cancelled queries: %v", failed, first)
	}
}
