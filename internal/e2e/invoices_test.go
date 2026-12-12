package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hms/internal/edge"
)

func TestInvoicesOverAPI(t *testing.T) {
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
	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		c := &client{t: t, base: web.URL}
		c.token = c.must("POST", "/api/v1/auth/login", map[string]string{"username": user, "password": "pass-" + user})["token"].(string)
		return c
	}
	desk, bar, maid := login("amaka", "frontdesk"), login("emeka", "pos"), login("joy", "housekeeping")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"guest": map[string]any{"name": "Ngozi Eze", "phone": "08031112222"}})
	ref := b["ref"].(string)

	admin.must("POST", "/api/v1/settings/invoice", map[string]any{"header": "12 Marina Road", "footer": "GTBank 0123456789", "receipt_width": 58})
	if s := bar.must("GET", "/api/v1/settings/invoice", nil); s["receipt_width"].(float64) != 58 {
		t.Fatalf("bar staff need the receipt settings: %v", s)
	}
	inv := desk.must("POST", "/api/v1/bookings/"+ref+"/invoices", map[string]any{"bill_to": "Zenith Oil Ltd"})
	num := inv["number"].(string)
	if !strings.HasPrefix(num, "INV-") || inv["status"] != "unpaid" || inv["total_kobo"].(float64) != 2500000 {
		t.Fatalf("invoice: %v", inv)
	}
	full := desk.must("GET", "/api/v1/invoices/"+num, nil)
	if full["snapshot"].(map[string]any)["footer"] != "GTBank 0123456789" {
		t.Fatalf("snapshot: %v", full)
	}
	desk.must("POST", "/api/v1/invoices/"+num+"/status", map[string]any{"status": "paid"})
	if status, _ := desk.call("POST", "/api/v1/invoices/"+num+"/status", map[string]any{"status": "void", "reason": "x"}); status != http.StatusForbidden {
		t.Fatalf("front desk voided an invoice: %d", status)
	}
	admin.must("POST", "/api/v1/invoices/"+num+"/status", map[string]any{"status": "void", "reason": "billed the wrong company"})
	if status, _ := maid.call("GET", "/api/v1/invoices", nil); status != http.StatusForbidden {
		t.Fatalf("housekeeping listed invoices: %d", status)
	}
	if status, _ := bar.call("POST", "/api/v1/settings/invoice", map[string]any{"receipt_width": 80}); status != http.StatusForbidden {
		t.Fatalf("bar staff changed invoice settings: %d", status)
	}
	list := desk.callList(t, "/api/v1/invoices?booking="+ref)
	if len(list) != 1 || list[0].(map[string]any)["status"] != "void" {
		t.Fatalf("list: %v", list)
	}
	_, raw := admin.call("GET", "/api/v1/audit", nil)
	if txt := jsonText(raw); !strings.Contains(txt, "invoice_created") || !strings.Contains(txt, "invoice_void") || !strings.Contains(txt, "billed the wrong company") {
		t.Fatalf("activity log: %s", txt)
	}
}
