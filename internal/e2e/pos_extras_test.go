package e2e

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"hms/internal/hotel"
)

// T22 through the staff API on a real hotel PC: a table bill, a discount
// (admin only until T15), a split bill paid two ways, and the payment rows
// reaching the VPS copy for the cashier close-out.
func TestPosExtrasAPI(t *testing.T) {
	data := t.TempDir()
	cloudSrv, _, _ := startCloudAt(t, data, "")
	code := signup(t, cloudSrv.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), cloudSrv.URL, code)
	admin := login(t, pc.http.URL, "admin", "admin-password")
	tundeStaff := admin.must("POST", "/api/v1/staff", map[string]any{"username": "tunde", "full_name": "Tunde", "password": "pass-tunde-12", "role": "pos"})
	tunde := login(t, pc.http.URL, "tunde", "pass-tunde-12")

	outlet := admin.must("POST", "/api/v1/outlets", map[string]any{"name": "Restaurant", "active": true})
	cat := admin.must("POST", "/api/v1/menu/categories", map[string]any{"outlet_id": outlet["id"], "name": "Food", "active": true})
	fish := admin.must("POST", "/api/v1/menu", map[string]any{"outlet_id": outlet["id"], "name": "Fish", "price_kobo": 600000,
		"category_id": cat["id"], "active": true})
	if st, _ := tunde.call("POST", "/api/v1/tables", map[string]any{"outlet_id": outlet["id"], "name": "T1", "active": true}); st != http.StatusForbidden {
		t.Fatalf("bar staff added a table: %d", st)
	}
	table := admin.must("POST", "/api/v1/tables", map[string]any{"outlet_id": outlet["id"], "name": "T1", "seats": 4, "active": true})

	o := tunde.must("POST", "/api/v1/orders", map[string]any{"outlet_id": outlet["id"], "table_id": table["id"]})
	ref := o["ref"].(string)
	if st, body := tunde.call("POST", "/api/v1/orders", map[string]any{"outlet_id": outlet["id"], "table_id": table["id"]}); st != http.StatusConflict || body["code"] != "table_busy" {
		t.Fatalf("second bill on T1: %d %v", st, body)
	}
	tunde.must("POST", "/api/v1/orders/"+ref+"/items", map[string]any{"menu_item_id": fish["id"], "qty": 2})
	if tables := tunde.callList(t, fmt.Sprintf("/api/v1/tables?outlet_id=%v", outlet["id"])); tables[0].(map[string]any)["order_ref"] != ref {
		t.Fatalf("table map: %v", tables)
	}

	// Out of the box, only admins give discounts.
	if st, _ := tunde.call("POST", "/api/v1/orders/"+ref+"/discount", map[string]any{"rate_bp": 1000, "reason": "Regular"}); st != http.StatusForbidden {
		t.Fatalf("bar staff gave a discount: %d", st)
	}
	// Given discounts (T15), Tunde needs a supervisor's PIN over ₦1,000.
	admin.must("POST", fmt.Sprintf("/api/v1/staff/%v/permissions", tundeStaff["id"]),
		map[string]any{"perms": []string{"pos.sell", "pos.split", "kitchen.work", "maintenance.report", "pos.discount"}})
	admin.must("POST", "/api/v1/settings/approvals", map[string]any{"discount_limit_kobo": 100000})
	admin.must("POST", "/api/v1/auth/pin", map[string]string{"password": "admin-password", "pin": "2468"})
	if st, body := tunde.call("POST", "/api/v1/orders/"+ref+"/discount", map[string]any{"rate_bp": 2000, "reason": "Birthday"}); st != http.StatusForbidden || body["code"] != "approval_required" {
		t.Fatalf("₦2,400 discount without approval: %d %v", st, body)
	}
	if got := tunde.must("POST", "/api/v1/orders/"+ref+"/discount", map[string]any{"rate_bp": 2000, "reason": "Birthday",
		"approval": map[string]string{"username": "admin", "pin": "2468"}}); got["discount_kobo"] != float64(240000) {
		t.Fatalf("approved discount: %v", got)
	}
	d := admin.must("POST", "/api/v1/orders/"+ref+"/discount", map[string]any{"rate_bp": 1000, "reason": "Regular"})
	if d["total_kobo"] != float64(1080000) || d["discount_kobo"] != float64(120000) {
		t.Fatalf("discount: %v", d)
	}
	if st, body := tunde.call("POST", "/api/v1/orders/"+ref+"/split-pay", map[string]any{"parts": []any{
		map[string]any{"amount_kobo": 500000, "method": "cash"}, map[string]any{"amount_kobo": 500000, "method": "pos"}}}); st != http.StatusBadRequest || body["code"] != "wrong_total" {
		t.Fatalf("parts short: %d %v", st, body)
	}
	paid := tunde.must("POST", "/api/v1/orders/"+ref+"/split-pay", map[string]any{"parts": []any{
		map[string]any{"amount_kobo": 500000, "method": "cash"}, map[string]any{"amount_kobo": 580000, "method": "pos"}}})
	if paid["status"] != "paid" || len(paid["payments"].([]any)) != 2 {
		t.Fatalf("split: %v", paid)
	}

	// The payment rows reach the VPS copy.
	eventually(t, "changes uploaded", func() bool {
		st := admin.must("GET", "/api/v1/status", nil)
		return st["online"] == true && st["changes_waiting_upload"] == float64(0)
	})
	files, _ := filepath.Glob(filepath.Join(data, "tenants", "*.db"))
	vps, err := hotel.Open(files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer vps.Close()
	a, _ := pc.srv.Hotel.GetOrder(context.Background(), ref)
	b, _ := vps.GetOrder(context.Background(), ref)
	if !reflect.DeepEqual(a, b) || len(b.Payments) != 2 {
		t.Fatalf("VPS copy:\n%+v\n%+v", a, b)
	}
}
