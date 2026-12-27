package cloud

import (
	"context"
	"strings"
	"testing"
)

// Every list whose pager offers a number of rows must really take it (T155).
func TestConsoleListsTakeTheRowsChosen(t *testing.T) {
	s, boss := consoleServer(t)
	for _, p := range []string{"/hotels", "/list/tasks", "/list/tasks_closed", "/list/enquiries", "/list/enquiries_done", "/list/reviews", "/list/audit", "/list/jobs", "/list/job_people", "/list/feature",
		"/ledger?kind=open", "/ledger?kind=paid", "/notes", "/notices", "/guide/hotels?page=1", "/guide/photos", "/guide/permissions", "/guide/photo-jobs",
		"/guide/list/imports", "/guide/list/reports", "/guide/list/doubles", "/guide/list/history", "/guide/list/claims", "/guide/list/invites", "/guide/leads", "/guide/same-phone", "/guide/checks",
		"/guide/positions/ready", "/guide/locate/candidates"} {
		for _, n := range []string{"10", "50"} {
			sep := "?"
			if strings.Contains(p, "?") {
				sep = "&"
			}
			code, r := call(s, boss, "GET", p+sep+"size="+n, nil)
			if got, _ := r["size"].(float64); code != 200 || (n == "10") != (got == 10) || (n == "50") != (got == 50) {
				t.Errorf("%s with %s rows: %d, size %v", p, n, code, r["size"])
			}
		}
	}
}

// The server writes down what SQLite needs to plan its searches.
func TestServerCountsRowsForSearches(t *testing.T) {
	s, _ := consoleServer(t)
	s.countRows(context.Background())
	var n int
	if s.control.db.QueryRow(`SELECT count(*) FROM sqlite_stat1 WHERE tbl='tenants'`).Scan(&n); n == 0 {
		t.Error("nothing counted in the platform's database")
	}
	if s.guide.DB.QueryRow(`SELECT count(*) FROM sqlite_stat1 WHERE tbl='hotels'`).Scan(&n); n == 0 {
		t.Error("nothing counted in the directory")
	}
}
