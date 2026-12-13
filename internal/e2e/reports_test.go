package e2e

import (
	"context"
	"encoding/csv"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

// download fetches a CSV report as the browser does, with the staff token.
func (c *client) download(t *testing.T, path string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", c.base+path, nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(body)
}

func TestReportsAndCSV(t *testing.T) {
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

	admin := &client{t: t, base: web.URL}
	admin.token = admin.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "amaka", "password": "pass-amaka", "role": "frontdesk"})
	desk := &client{t: t, base: web.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "amaka", "password": "pass-amaka"})["token"].(string)

	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	admin.must("POST", "/api/v1/taxes", map[string]any{"name": "VAT", "rate_bp": 750, "applies_to": "all", "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	month := today[:7]
	from := month + "-01"
	to := addDate(t, from, 31)[:7] + "-01" // the first of next month

	// A walk-in whose name would run as a formula in Excel, paying cash; then
	// checks out (back-dated stays aren't possible, so check-out is today).
	b := admin.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"check_in_now": true, "guest": map[string]any{"name": "=HYPERLINK(\"http://x\")", "phone": "08031234567"}})
	ref := b["ref"].(string)
	admin.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "charge", "description": "Laundry", "amount_kobo": 300000})
	admin.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 3010000})
	admin.must("POST", "/api/v1/bookings/"+ref+"/check-out", map[string]any{})

	q := "?from=" + from + "&to=" + to
	tax := admin.must("GET", "/api/v1/reports/taxes"+q, nil)
	if tax["tax_kobo"].(float64) != 210000 || len(tax["bills"].([]any)) != 1 { // 7.5% of 28,000
		t.Fatalf("tax report: %v", tax)
	}
	if pay := admin.must("GET", "/api/v1/reports/payments"+q, nil); pay["total_kobo"].(float64) != 3010000 {
		t.Fatalf("payments report: %v", pay)
	}
	for _, path := range []string{"/api/v1/reports/sales" + q, "/api/v1/reports/stock", "/api/v1/reports/sources" + q} {
		admin.must("GET", path, nil)
	}

	for _, name := range []string{"rooms", "payments", "sales-items", "sales-outlets", "sales-staff", "sales-methods",
		"stock", "taxes", "tax-bills", "sources"} {
		status, head, body := admin.download(t, "/api/v1/reports/csv/"+name+q)
		if status != http.StatusOK || !strings.HasPrefix(head.Get("Content-Type"), "text/csv") {
			t.Fatalf("%s: %d %s", name, status, head.Get("Content-Type"))
		}
		if !strings.HasPrefix(body, "\xEF\xBB\xBF") {
			t.Fatalf("%s: no byte-order mark, so Excel would garble ₦", name)
		}
		if !strings.Contains(head.Get("Content-Disposition"), `attachment; filename="`) {
			t.Fatalf("%s: %s", name, head.Get("Content-Disposition"))
		}
		rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xEF\xBB\xBF"))).ReadAll()
		if err != nil || len(rows) < 2 || rows[len(rows)-1][0] != "Total" || !strings.Contains(body, "\r\n") {
			t.Fatalf("%s: %v\n%s", name, err, body)
		}
	}

	_, head, body := admin.download(t, "/api/v1/reports/csv/tax-bills"+q)
	if !strings.Contains(head.Get("Content-Disposition"), `filename="Tax by bill `+month+`.csv"`) {
		t.Fatalf("file name: %s", head.Get("Content-Disposition"))
	}
	rows, _ := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, "\xEF\xBB\xBF"))).ReadAll()
	want := []string{"Closed", "Booking", "Guest", "Room", "Check-in", "Check-out", "Status", "Room (₦)", "Other charges (₦)",
		"Discounts (₦)", "VAT 7.5% (₦)", "Tax total (₦)", "Bill total (₦)"}
	if strings.Join(rows[0], "|") != strings.Join(want, "|") {
		t.Fatalf("header: %q", rows[0])
	}
	bill := rows[1]
	if bill[1] != ref || bill[2] != `'=HYPERLINK("http://x")` || bill[7] != "25000.00" || bill[8] != "3000.00" ||
		bill[10] != "2100.00" || bill[12] != "30100.00" {
		t.Fatalf("bill row: %q", bill)
	}
	if total := rows[len(rows)-1]; total[10] != "2100.00" || total[12] != "30100.00" {
		t.Fatalf("total row: %q", total)
	}

	// Reports are for admins only.
	if status, _, _ := desk.download(t, "/api/v1/reports/csv/taxes"+q); status != http.StatusForbidden {
		t.Fatalf("front desk downloaded the tax report: %d", status)
	}
	if status, _ := desk.call("GET", "/api/v1/reports/sales"+q, nil); status != http.StatusForbidden {
		t.Fatalf("front desk read sales: %d", status)
	}
	if status, _, _ := admin.download(t, "/api/v1/reports/csv/nope"+q); status != http.StatusNotFound {
		t.Fatalf("unknown report: %d", status)
	}
	if status, _, _ := admin.download(t, "/api/v1/reports/csv/taxes?from=2026-12-31&to=2026-12-01"); status != http.StatusBadRequest {
		t.Fatalf("backwards period: %d", status)
	}
}
