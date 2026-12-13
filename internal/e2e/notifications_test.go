package e2e

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func noteKinds(t *testing.T, c *client) (int, map[string]int) {
	t.Helper()
	n := c.must("GET", "/api/v1/notifications", nil)
	kinds := map[string]int{}
	for _, it := range n["items"].([]any) {
		kinds[it.(map[string]any)["kind"].(string)]++
	}
	return int(n["unread"].(float64)), kinds
}

// T27 end to end: a guest books online on the VPS, the hotel PC confirms
// it, and the bell on the hotel PC tells the front desk (only), once. Then a
// dish ready reaches the bar but not housekeeping, and each person reads and
// removes only their own.
func TestStaffNotificationsAPI(t *testing.T) {
	cloudSrv, _, _ := startCloudAt(t, t.TempDir(), "")
	code := signup(t, cloudSrv.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), cloudSrv.URL, code)
	admin := login(t, pc.http.URL, "admin", "admin-password")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "sell_online": true})
	admin.must("POST", "/api/v1/rooms", map[string]any{"number": "201", "room_type_id": rt["id"], "active": true})
	for user, role := range map[string]string{"amaka": "frontdesk", "bisi": "housekeeping", "tunde": "pos", "kemi": "kitchen"} {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "full_name": user, "password": "pass-" + user + "-12", "role": role})
	}
	amaka := login(t, pc.http.URL, "amaka", "pass-amaka-12")
	bisi := login(t, pc.http.URL, "bisi", "pass-bisi-12")
	tunde := login(t, pc.http.URL, "tunde", "pass-tunde-12")
	kemi := login(t, pc.http.URL, "kemi", "pass-kemi-12")

	public := &client{t: t, base: cloudSrv.URL + "/h/palmview"}
	in := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	out := time.Now().AddDate(0, 0, 12).Format("2006-01-02")
	eventually(t, "rooms synced and hotel online", func() bool {
		_, a := public.call("GET", "/api/availability?check_in="+in+"&check_out="+out, nil)
		return a["booking_open"] == true
	})
	status, b := public.call("POST", "/api/book", map[string]any{"request_id": "n-1", "room_type_id": rt["id"], "check_in": in, "check_out": out,
		"guest": map[string]string{"name": "Guest One", "phone": "+2348022222222"}})
	if status != http.StatusOK || b["status"] != "confirmed" {
		t.Fatalf("online booking: %d %v", status, b)
	}
	// The same request again (a retry): still one notification.
	public.call("POST", "/api/book", map[string]any{"request_id": "n-1", "room_type_id": rt["id"], "check_in": in, "check_out": out,
		"guest": map[string]string{"name": "Guest One", "phone": "+2348022222222"}})

	unread, kinds := noteKinds(t, amaka)
	if unread != 1 || kinds["online_booking"] != 1 {
		t.Fatalf("front desk: %d %v", unread, kinds)
	}
	items := amaka.must("GET", "/api/v1/notifications", nil)["items"].([]any)
	if items[0].(map[string]any)["link"] != "#/booking/"+b["ref"].(string) {
		t.Fatalf("link: %v", items[0])
	}
	for name, c := range map[string]*client{"housekeeping": bisi, "bar": tunde, "kitchen": kemi} {
		if unread, kinds := noteKinds(t, c); unread != 0 || len(kinds) != 0 {
			t.Fatalf("%s got %v", name, kinds)
		}
	}

	// A dish ready: the bar and the desk, not the kitchen that cooked it or housekeeping.
	outlet := admin.must("POST", "/api/v1/outlets", map[string]any{"name": "Restaurant", "active": true})
	item := admin.must("POST", "/api/v1/menu", map[string]any{"outlet_id": outlet["id"], "name": "Pepper soup", "price_kobo": 250000, "kitchen": true, "active": true})
	order := tunde.must("POST", "/api/v1/orders", map[string]any{"outlet_id": outlet["id"], "label": "Table 2"})
	order = tunde.must("POST", "/api/v1/orders/"+order["ref"].(string)+"/items", map[string]any{"menu_item_id": item["id"], "qty": 1})
	line := order["lines"].([]any)[0].(map[string]any)["id"]
	kemi.must("POST", fmt.Sprintf("/api/v1/kitchen/lines/%v", line), map[string]any{"status": "ready"})
	if _, kinds := noteKinds(t, tunde); kinds["dish_ready"] != 1 {
		t.Fatalf("bar: %v", kinds)
	}
	if _, kinds := noteKinds(t, kemi); len(kinds) != 0 {
		t.Fatalf("kitchen: %v", kinds)
	}
	if _, kinds := noteKinds(t, bisi); len(kinds) != 0 {
		t.Fatalf("housekeeping: %v", kinds)
	}

	// Reading and removing are each person's own.
	n := amaka.must("POST", "/api/v1/notifications/read", map[string]any{})
	if n["unread"] != float64(0) {
		t.Fatalf("after read all: %v", n["unread"])
	}
	if unread, _ := noteKinds(t, tunde); unread != 1 {
		t.Fatalf("Amaka's read-all touched the bar: %d", unread)
	}
	ids := map[string]string{}
	for _, it := range n["items"].([]any) {
		m := it.(map[string]any)
		ids[m["kind"].(string)] = fmt.Sprint(m["id"])
	}
	if st, _ := tunde.call("DELETE", "/api/v1/notifications/"+ids["online_booking"], nil); st != http.StatusNotFound {
		t.Fatalf("the bar removed the desk's notification: %d", st)
	}
	first := ids["dish_ready"]
	amaka.must("DELETE", "/api/v1/notifications/"+first, nil)
	if _, kinds := noteKinds(t, amaka); len(kinds) != 1 {
		t.Fatalf("after removing one: %v", kinds)
	}
	if _, kinds := noteKinds(t, tunde); kinds["dish_ready"] != 1 {
		t.Fatalf("Amaka's removal touched the bar: %v", kinds)
	}
}
