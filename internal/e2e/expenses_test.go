package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

// Expenses and the profit view over the staff API, with who may see what
// (T20): salaries are in there, so only admins see the full list, the
// report and profit.
func TestExpensesOverAPI(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password"})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()

	admin := staffLogin(t, web.URL, "admin", "admin-password")
	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		return staffLogin(t, web.URL, user, "pass-"+user)
	}
	desk, otherDesk, bar := login("amaka", "frontdesk"), login("bayo", "frontdesk"), login("emeka", "pos")
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)

	// The front desk records diesel bought at night; the boss records salaries.
	diesel := desk.must("POST", "/api/v1/expenses", map[string]any{"date": today, "category": "diesel", "amount_kobo": 4_500_000,
		"description": "100 litres", "paid_by": "Petty cash"})
	admin.must("POST", "/api/v1/expenses", map[string]any{"date": today, "category": "Salaries", "amount_kobo": 30_000_000, "method": "transfer"})
	if diesel["category"] != "Diesel" || diesel["staff_name"] == "" {
		t.Fatalf("saved: %v", diesel)
	}
	if status, _ := bar.call("POST", "/api/v1/expenses", map[string]any{"date": today, "category": "Ice", "amount_kobo": 100}); status != http.StatusForbidden {
		t.Fatalf("bar staff recorded an expense: %d", status)
	}
	if status, _ := desk.call("POST", "/api/v1/expenses", map[string]any{"date": addDate(t, today, 1), "category": "Diesel", "amount_kobo": 100}); status != http.StatusBadRequest {
		t.Fatalf("expense dated tomorrow: %d", status)
	}

	// Each front-desk clerk sees only what they recorded; the admin sees all.
	if list := desk.callList(t, "/api/v1/expenses"); len(list) != 1 || list[0].(map[string]any)["category"] != "Diesel" {
		t.Fatalf("front desk list: %v", list)
	}
	if list := otherDesk.callList(t, "/api/v1/expenses"); len(list) != 0 {
		t.Fatalf("another clerk saw expenses: %v", list)
	}
	if list := admin.callList(t, "/api/v1/expenses"); len(list) != 2 {
		t.Fatalf("admin list: %v", list)
	}
	// Report, profit, download and voiding are for admins only.
	for _, path := range []string{"/api/v1/reports/expenses", "/api/v1/reports/profit", "/api/v1/reports/csv/expenses"} {
		if status, _ := desk.call("GET", path, nil); status != http.StatusForbidden {
			t.Errorf("front desk opened %s: %d", path, status)
		}
	}
	id := fmt.Sprint(diesel["id"])
	if status, _ := desk.call("POST", "/api/v1/expenses/"+id+"/void", map[string]any{"reason": "oops"}); status != http.StatusForbidden {
		t.Fatalf("front desk voided an expense: %d", status)
	}
	rep := admin.must("GET", "/api/v1/reports/expenses", nil)
	if rep["total_kobo"] != float64(34_500_000) {
		t.Fatalf("expense report: %v", rep)
	}
	profit := admin.must("GET", "/api/v1/reports/profit", nil)
	if profit["expenses_kobo"] != float64(34_500_000) || profit["profit_kobo"] != float64(-34_500_000) || len(profit["months"].([]any)) != 12 {
		t.Fatalf("profit: %v", profit)
	}
	admin.must("POST", "/api/v1/expenses/"+id+"/void", map[string]any{"reason": "Bought with the hotel card, already counted"})
	if rep = admin.must("GET", "/api/v1/reports/expenses", nil); rep["total_kobo"] != float64(30_000_000) {
		t.Fatalf("after voiding: %v", rep)
	}

	// The download for the accountant: the voided line is listed but not added.
	res, csv := send(t, "GET", web.URL+"/api/v1/reports/csv/expenses", "", admin.token, "", nil)
	if res.StatusCode != http.StatusOK || !strings.Contains(csv, "Voided: Bought with the hotel card") || !strings.Contains(csv, "Total,,,300000.00") {
		t.Fatalf("CSV: %d\n%s", res.StatusCode, csv)
	}

	// The activity log.
	var log []string
	for _, e := range admin.callList(t, "/api/v1/audit") {
		if a := e.(map[string]any)["action"].(string); strings.HasPrefix(a, "expense_") {
			log = append(log, a)
		}
	}
	if strings.Join(log, " ") != "expense_voided expense_added expense_added" {
		t.Fatalf("activity log: %v", log)
	}
}
