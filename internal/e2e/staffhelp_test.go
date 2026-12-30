package e2e

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The front desk answers a guest from the staff app: the hotel sees who
// answered, the guest sees only the hotel, and staff without the permission
// or from another hotel are refused (T190).
func TestFrontDeskAnswersAGuest(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, admin, rt := cloudHotel(t, ts, "palmcourt")
	_, other, _ := cloudHotel(t, ts, "lagoonview")
	ref, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	staff := func(name, role string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": name, "full_name": "Ngozi " + name, "password": name + "-password", "role": role})
		return staffLogin(t, ts.URL+"/h/palmcourt/staff", name, name+"-password")
	}
	desk, cleaner := staff("desk", "frontdesk"), staff("cleaner", "housekeeping")
	if postHelp(t, ts.URL+page+"/help", url.Values{"about": {"arrival"}, "words": {"Can I come at 9am?"}, "once": {"guest-ask-1"}}) != 303 {
		t.Fatal("asking")
	}
	if desk.must("GET", "/api/v1/status", nil)["guest_help"] != float64(1) {
		t.Fatal("the menu should show one waiting")
	}
	id := jsonText(desk.must("GET", "/api/v1/help", nil)["items"].([]any)[0].(map[string]any)["request"].(map[string]any)["id"])
	if c, _ := cleaner.call("GET", "/api/v1/help", nil); c != http.StatusForbidden {
		t.Error("housekeeping read it", c)
	}
	if c, _ := other.call("GET", "/api/v1/help/"+id, nil); c != http.StatusNotFound {
		t.Error("another hotel's staff read it", c)
	}
	in := map[string]any{"rev": 1, "do": "wrote", "words": "Yes, from 9am.", "once": "desk-00001", "by": "Somebody Else"}
	if c, _ := other.call("POST", "/api/v1/help/"+id, in); c != http.StatusNotFound {
		t.Error("another hotel's staff answered it", c)
	}
	r := desk.must("POST", "/api/v1/help/"+id, in)
	if r["told"] != true || !strings.Contains(fmt.Sprint(r["log"]), "Ngozi desk") || strings.Contains(fmt.Sprint(r["log"]), "Somebody Else") {
		t.Fatal(r)
	}
	if !strings.Contains(fmt.Sprint(owner.must("GET", "/owner/api/help/"+id, nil)["log"]), "Ngozi desk") {
		t.Error("the owner should see who answered")
	}
	if p := getPage(t, ts.URL+page+"/help"); !strings.Contains(p, "Yes, from 9am.") || strings.Contains(p, "Ngozi") {
		t.Error("the guest sees the hotel's answer, not the person's name")
	}
	if log := fmt.Sprint(admin.must("GET", "/api/v1/audit", nil)); !strings.Contains(log, "guest_help_wrote") || strings.Contains(log, "from 9am") {
		t.Error("the activity log should say who answered, without the words")
	}

	// The link went to the wrong person: the old one ends, the new one goes
	// to the booking's own phone, and only so many times a day.
	if c, _ := other.call("POST", "/api/v1/help/new-link", map[string]any{"ref": ref}); c != 400 {
		t.Error("another hotel replaced it", c)
	}
	if r := desk.must("POST", "/api/v1/help/new-link", map[string]any{"ref": " " + strings.ToLower(ref[3:])}); r["told"] != true {
		t.Fatal(r)
	}
	for _, p := range []string{"", "/help", "/pdf"} {
		if res, err := http.Get(ts.URL + page + p); err != nil || res.StatusCode != 404 {
			t.Errorf("the old link%s still opens: %d", p, res.StatusCode)
		}
	}
	sms := box.one(t, "new link to your booking")
	fresh := ts.URL + "/r/" + strings.Fields(strings.SplitN(sms, "/r/", 2)[1])[0]
	if p := getPage(t, fresh+"/help"); !strings.Contains(p, "Yes, from 9am.") {
		t.Error("the new link should open the same requests")
	}
	owner.must("POST", "/owner/api/help/new-link", map[string]any{"ref": ref})
	desk.must("POST", "/api/v1/help/new-link", map[string]any{"ref": ref})
	if c, _ := desk.call("POST", "/api/v1/help/new-link", map[string]any{"ref": ref}); c != 400 {
		t.Error("a fourth in one day", c)
	}
	if b := admin.must("GET", "/api/v1/bookings/"+ref, nil)["booking"].(map[string]any); b["status"] != "confirmed" {
		t.Error("the booking changed", b)
	}
}

// A hotel with its own PC answers through its link, and says so plainly when
// it has no internet (T190).
func TestFrontDeskAnswersFromTheHotelPC(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	net := newInternet(t, ts.URL)
	code := signup(t, ts.URL, "lagoon", "edge")
	pc := startEdge(t, t.TempDir(), net.srv.URL, code)
	owner := ownerLogin(t, ts.URL, "lagoon")
	eventually(t, "hotel online", func() bool { _, st := owner.call("GET", "/owner/api/status", nil); return st["online"] == true })
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})
	takesTransfers(t, owner)
	eventually(t, "room for sale", func() bool { return strings.Contains(getPage(t, ts.URL+"/h/lagoon/"), "Deluxe") })
	_, page := helpStay(t, box, ts.URL, owner, "lagoon", rt, "req-1", "Tolu Bakare")
	if postHelp(t, ts.URL+page+"/help", url.Values{"about": {"room"}, "words": {"No hot water"}, "once": {"guest-ask-1"}}) != 303 {
		t.Fatal("asking")
	}
	id := jsonText(desk.must("GET", "/api/v1/help", nil)["items"].([]any)[0].(map[string]any)["request"].(map[string]any)["id"])
	eventually(t, "the count in the menu", func() bool { return desk.must("GET", "/api/v1/status", nil)["guest_help"] == float64(1) })

	net.up.Store(false)
	in := map[string]any{"rev": 1, "do": "wrote", "words": "Someone is coming up.", "once": "desk-00001"}
	if c, out := desk.call("POST", "/api/v1/help/"+id, in); c != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(out["error"]), "Nothing was sent") {
		t.Fatal("offline:", c, out)
	}
	desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000, "capacity": 2}) // work goes on
	net.up.Store(true)
	if r := desk.must("POST", "/api/v1/help/"+id, in); r["told"] != true {
		t.Fatal(r)
	}
	if c, _ := desk.call("POST", "/api/v1/help/"+id, map[string]any{"rev": 1, "do": "wrote", "words": "Old screen", "once": "desk-00002"}); c == 200 {
		t.Error("an old screen was accepted")
	}
	if !strings.Contains(getPage(t, ts.URL+page+"/help"), "Someone is coming up.") {
		t.Error("the answer didn't reach the guest")
	}
}
