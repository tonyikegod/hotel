package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// A cashier at the hotel opens a shift, takes money on a bill and at the
// bar, closes ₦500 short with a note, and the owner sees the close-out on
// the VPS (T16).
func TestCashShiftReachesOwner(t *testing.T) {
	data := t.TempDir()
	cloudSrv, _, _ := startCloudAt(t, data, "")
	code := signup(t, cloudSrv.URL, "cashinn", "edge")
	pc := startEdge(t, t.TempDir(), cloudSrv.URL, code)
	admin := login(t, pc.http.URL, "admin", "admin-password")
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "funmi", "full_name": "Funmi Ade", "password": "pass-funmi-12", "role": "frontdesk"})
	admin.must("POST", "/api/v1/staff", map[string]any{"username": "emeka", "full_name": "Emeka Obi", "password": "pass-emeka-12", "role": "pos"})
	funmi := login(t, pc.http.URL, "funmi", "pass-funmi-12")
	emeka := login(t, pc.http.URL, "emeka", "pass-emeka-12")

	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	room := admin.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	b := funmi.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": today, "check_out": addDate(t, today, 1),
		"check_in_now": true, "guest": map[string]any{"name": "Kemi Ade", "phone": "08031112222"}})
	ref := b["ref"].(string)

	if cur := funmi.must("GET", "/api/v1/shifts/current", nil); cur["shift"] != nil {
		t.Fatalf("no shift yet: %v", cur)
	}
	s := funmi.must("POST", "/api/v1/shifts", map[string]any{"float_kobo": 1000000})
	id := fmt.Sprint(s["id"])
	if st, out := funmi.call("POST", "/api/v1/shifts", map[string]any{"float_kobo": 0}); st != http.StatusConflict {
		t.Fatalf("second shift: %d %v", st, out)
	}
	funmi.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 2500000})
	funmi.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "transfer", "amount_kobo": 500000})
	outlet := admin.must("POST", "/api/v1/outlets", map[string]any{"name": "Bar", "active": true})
	beer := admin.must("POST", "/api/v1/menu", map[string]any{"outlet_id": outlet["id"], "name": "Beer", "price_kobo": 150000, "active": true})
	o := funmi.must("POST", "/api/v1/orders", map[string]any{"outlet_id": outlet["id"], "label": "Pool"})
	funmi.must("POST", "/api/v1/orders/"+o["ref"].(string)+"/items", map[string]any{"menu_item_id": beer["id"], "qty": 2})
	funmi.must("POST", "/api/v1/orders/"+o["ref"].(string)+"/pay", map[string]any{"method": "cash"})

	cur := funmi.must("GET", "/api/v1/shifts/current", nil)["shift"].(map[string]any)
	// ₦10,000 float + ₦25,000 bill + ₦3,000 bar.
	if cur["expected_cash_kobo"] != float64(3800000) || cur["transfer_kobo"] != float64(500000) {
		t.Fatalf("running shift: %v", cur)
	}
	// Another cashier can't see or close it; ids give nothing away.
	if st, _ := emeka.call("GET", "/api/v1/shifts/"+id, nil); st != http.StatusNotFound {
		t.Fatalf("someone else's shift: %d", st)
	}
	if st, _ := emeka.call("POST", "/api/v1/shifts/"+id+"/close", map[string]any{"counted_cash_kobo": 0, "note": "x"}); st != http.StatusNotFound {
		t.Fatalf("closing someone else's shift: %d", st)
	}
	if list := emeka.mustList(t, "GET", "/api/v1/shifts", nil); len(list) != 0 {
		t.Fatalf("Emeka sees other shifts: %v", list)
	}
	if st, out := funmi.call("POST", "/api/v1/shifts/"+id+"/close", map[string]any{"counted_cash_kobo": 3750000}); st != http.StatusBadRequest || out["code"] != "note_needed" {
		t.Fatalf("short without a note: %d %v", st, out)
	}
	done := funmi.must("POST", "/api/v1/shifts/"+id+"/close", map[string]any{"counted_cash_kobo": 3750000, "counted_transfer_kobo": 500000, "note": "gave change twice"})
	if done["cash_difference_kobo"] != float64(-50000) || done["transfer_difference_kobo"] != float64(0) || len(done["payments"].([]any)) != 3 {
		t.Fatalf("closed: %v", done)
	}
	if list := admin.mustList(t, "GET", "/api/v1/shifts", nil); len(list) != 1 {
		t.Fatalf("admin's list: %v", list)
	}

	// The owner sees it on the VPS once the hotel has sent its changes.
	owner := ownerLogin(t, cloudSrv.URL, "cashinn")
	eventually(t, "the shift on the owner dashboard", func() bool {
		res, body := send(t, "GET", cloudSrv.URL+"/owner/api/shifts", "", owner.token, "", nil)
		var list []any
		if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &list) != nil || len(list) != 1 {
			return false
		}
		s := list[0].(map[string]any)
		return s["staff_name"] == "Funmi Ade" && s["cash_difference_kobo"] == float64(-50000) && s["note"] == "gave change twice"
	})
}
