package e2e

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A group booking over the staff API at a hotel with its own PC (T11): who
// may do what, the activity log, and the group reaching the VPS copy.
func TestGroupBookingOverAPI(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "palmview", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	admin := staffLogin(t, pc.http.URL, "admin", "admin-password")
	login := func(user, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": user, "password": "pass-" + user, "role": role})
		return staffLogin(t, pc.http.URL, user, "pass-"+user)
	}
	desk, bar := login("amaka", "frontdesk"), login("emeka", "pos")
	rt := admin.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2500000})
	rooms := map[string]any{}
	for _, n := range []string{"101", "102", "103"} {
		rooms[n] = admin.must("POST", "/api/v1/rooms", map[string]any{"number": n, "room_type_id": rt["id"], "active": true})["id"]
	}
	today := admin.must("GET", "/api/v1/me", nil)["today"].(string)
	out := addDate(t, today, 2)

	if status, _ := bar.call("GET", "/api/v1/groups", nil); status != http.StatusForbidden {
		t.Fatalf("bar staff saw the groups: %d", status)
	}
	// Room 103 is taken: the group is refused and nothing is booked.
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms["103"], "check_in": today, "check_out": out,
		"guest": map[string]string{"name": "Walk In", "phone": "0802"}})
	group := map[string]any{"name": "Okafor wedding", "check_in": today, "check_out": out,
		"contact": map[string]string{"name": "Chika Okafor", "phone": "08031112222"},
		"rooms":   []map[string]any{{"room_id": rooms["101"]}, {"room_id": rooms["102"], "guest": map[string]string{"name": "Bola Ade"}}, {"room_id": rooms["103"]}}}
	if status, res := desk.call("POST", "/api/v1/groups", group); status == http.StatusOK || !strings.Contains(fmt.Sprint(res["error"]), "103") {
		t.Fatalf("group with a taken room: %d %v", status, res)
	}
	group["rooms"] = group["rooms"].([]map[string]any)[:2]
	bill := desk.must("POST", "/api/v1/groups", group)
	gid := fmt.Sprint(bill["group"].(map[string]any)["id"])
	if bill["balance_kobo"] != float64(10_000_000) || len(bill["rooms"].([]any)) != 2 {
		t.Fatalf("group bill: %v", bill)
	}

	// Paid by one transfer, sent twice by a double tap: counted once.
	for range 2 {
		bill = desk.must("POST", "/api/v1/groups/"+gid+"/payments", map[string]any{"amount_kobo": 6_000_000, "method": "transfer", "reference": "TRF-1"})
	}
	if bill["balance_kobo"] != float64(4_000_000) {
		t.Fatalf("after the transfer: %v", bill["balance_kobo"])
	}
	if bill = desk.must("POST", "/api/v1/groups/"+gid+"/check-in", nil); bill["statuses"].(map[string]any)["checked_in"] != float64(2) {
		t.Fatalf("group check-in: %v", bill["statuses"])
	}
	// The front desk can't let a group leave owing; an admin can.
	if status, _ := desk.call("POST", "/api/v1/groups/"+gid+"/check-out", map[string]any{}); status == http.StatusOK {
		t.Fatal("group checked out with ₦40,000 owing")
	}
	if status, _ := desk.call("POST", "/api/v1/groups/"+gid+"/check-out", map[string]any{"force": true}); status != http.StatusForbidden {
		t.Fatalf("front desk forced a group check-out: %d", status)
	}
	if bill = admin.must("POST", "/api/v1/groups/"+gid+"/check-out", map[string]any{"force": true}); bill["statuses"].(map[string]any)["checked_out"] != float64(2) {
		t.Fatalf("forced check-out: %v", bill["statuses"])
	}

	// The activity log.
	var actions []string
	for _, e := range admin.callList(t, "/api/v1/audit") {
		e := e.(map[string]any)
		if strings.HasPrefix(e["action"].(string), "group_") {
			actions = append(actions, e["action"].(string)+":"+e["details"].(string))
		}
	}
	log := strings.Join(actions, " | ")
	for _, want := range []string{"group_booking:Okafor wedding: rooms 101, 102", "group_payment:transfer 60000", "group_check_in",
		"group_check_out:Okafor wedding: forced with 40000 owing"} {
		if !strings.Contains(log, want) {
			t.Errorf("activity log lacks %q: %s", want, log)
		}
	}

	// The VPS copy knows the rooms belong to the group.
	owner := ownerLogin(t, ts.URL, "palmview")
	eventually(t, "group on the VPS", func() bool {
		n := 0
		for _, b := range owner.callList(t, "/owner/api/bookings?from="+today+"&to="+out) {
			if b.(map[string]any)["group_name"] == "Okafor wedding" {
				n++
			}
		}
		return n == 2
	})
}
