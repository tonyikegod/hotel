package staffapi

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Pressing a report again and again leaves room for the front desk (T237).
func TestReportsWaitTheirTurn(t *testing.T) {
	a := &API{big: make(chan struct{}, atOnce)}
	ctx := context.Background()
	for range atOnce {
		if !a.turn(ctx) {
			t.Fatal("no room for the first reports")
		}
	}
	gone, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if a.turn(gone) {
		t.Fatal("more reports at once than allowed")
	}
	<-a.big // one is done
	if !a.turn(ctx) {
		t.Fatal("the next report didn't get its turn")
	}
	for path, want := range map[string]bool{"GET /api/v1/reports/profit": true, "GET /api/v1/accounts/statements": true, "GET /api/v1/board": false,
		"POST /api/v1/accounts/journals": false, "GET /api/v1/bookings": false} {
		m, p, _ := strings.Cut(path, " ")
		if isReport(httptest.NewRequest(m, p, nil)) != want {
			t.Error(path)
		}
	}
}
