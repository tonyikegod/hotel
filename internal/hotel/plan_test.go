package hotel

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"
)

// queryPlan returns SQLite's plan for a query, one step per line.
func queryPlan(t testing.TB, db *sql.DB, q string, args ...any) string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+q, args...)
	if err != nil {
		t.Fatalf("explain: %v\n%s", err, q)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		rows.Scan(&id, &parent, &unused, &detail)
		out = append(out, detail)
	}
	return strings.Join(out, "\n")
}

// TestExplainBig prints the plan and the time of one query on the BIG test
// hotel, for working on speed (T61). It skips unless both are given:
//
//	HMS_BIG_HOTEL=/dev/shm/big/hotel.db HMS_EXPLAIN="SELECT ..." go test -tags devsqlite -run ExplainBig -v ./internal/hotel/
func TestExplainBig(t *testing.T) {
	path, q := os.Getenv("HMS_BIG_HOTEL"), os.Getenv("HMS_EXPLAIN")
	if path == "" || q == "" {
		t.Skip("set HMS_BIG_HOTEL and HMS_EXPLAIN")
	}
	h, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	t.Logf("plan:\n%s", queryPlan(t, h.db, q))
	start := time.Now()
	rows, err := h.db.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		n++
	}
	rows.Close()
	t.Logf("%d rows in %s", n, time.Since(start))
}
