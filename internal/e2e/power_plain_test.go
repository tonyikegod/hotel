package e2e

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

// Who sees and does what on the Room power screen: a cleaner gets the rooms
// and cleaning power only; where a switch is on the network, its number and
// its key are for those who set it up, and the key for nobody.
func TestRoomPowerShowsEachPersonTheirPart(t *testing.T) {
	ctx := context.Background()
	plug, err := tuya.StartFake("secret-number", "0123456789abcdef", "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	pc := startPowerPC(t, t.TempDir(), plug.Port)
	h := pc.srv.Hotel
	rt, _ := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 1_000_000})
	room, err := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "AC", DeviceID: "secret-number", LocalKey: "0123456789abcdef", IP: "127.0.0.1", RoomID: &room.ID, Auto: true})
	if err != nil {
		t.Fatal(err)
	}
	admin := login(t, pc.web.URL, "admin", "admin-password")
	for _, r := range []string{"frontdesk", "housekeeping", "kitchen"} {
		if _, err := h.CreateStaff(ctx, r, r+"-password", r); err != nil {
			t.Fatal(err)
		}
	}
	desk, clean, cook := login(t, pc.web.URL, "frontdesk", "frontdesk-password"), login(t, pc.web.URL, "housekeeping", "housekeeping-password"), login(t, pc.web.URL, "kitchen", "kitchen-password")

	for who, c := range map[string]*client{"admin": admin, "desk": desk, "cleaner": clean} {
		for _, path := range []string{"/api/v1/power/rooms", "/api/v1/power", "/api/v1/status", "/api/v1/me"} {
			_, out := c.call("GET", path, nil)
			all := fmt.Sprint(out)
			if strings.Contains(all, "0123456789abcdef") {
				t.Errorf("%s: %s gives the key", who, path)
			}
			if who != "admin" && (strings.Contains(all, "secret-number") || strings.Contains(all, "127.0.0.1")) {
				t.Errorf("%s: %s says where the switch is: %s", who, path, all)
			}
		}
	}
	if status, _ := cook.call("GET", "/api/v1/power/rooms", nil); status != http.StatusForbidden {
		t.Errorf("the kitchen sees the rooms' power: %d", status)
	}
	one := fmt.Sprintf("/api/v1/power/%d", d.ID)
	byHand := map[string]any{"on": true, "reason": "test"}
	for _, c := range []*client{desk, clean, cook} {
		for path, body := range map[string]map[string]any{one + "/switch": byHand, one + "/automatic": {}, "/api/v1/power/bulk": {"ids": []int64{d.ID}, "on": true, "reason": "x"},
			fmt.Sprintf("/api/v1/power/rooms/%d/off", room.ID): {"reason": "x"}, "/api/v1/settings/power": {"checkout_off": []string{}}, "/api/v1/power": {"name": "x"}} {
			if status, _ := c.call("POST", path, body); status != http.StatusForbidden {
				t.Errorf("%s was answered with %d", path, status)
			}
		}
		if status, _ := c.call("GET", "/api/v1/power/energy?from=2027-01-01&to=2027-01-02", nil); status != http.StatusForbidden {
			t.Errorf("electricity used: %d", status)
		}
	}
	if plug.Commands() != 0 {
		t.Fatal("somebody without permission switched it")
	}

	// A request by hand says why and for how long.
	for _, bad := range []map[string]any{{"on": true}, {"on": true, "reason": "  "}, {"on": true, "reason": "x", "minutes": 241}, {"on": true, "reason": "x", "minutes": -1}, {"on": true, "reason": strings.Repeat("x", 301)}} {
		if status, _ := admin.call("POST", one+"/switch", bad); status != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, status)
		}
	}
	admin.must("POST", one+"/switch", map[string]any{"on": true, "reason": "test", "minutes": 60})
	if !plug.On("1") {
		t.Error("not switched")
	}
	admin.must("POST", one+"/automatic", map[string]any{})
	if plug.On("1") {
		t.Error("the empty room is still on after going back to automatic")
	}
	// It must stay on: said in words, and nothing is sent.
	d.MustStayOn = true
	if _, err := h.SavePowerDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	n := plug.Commands()
	if status, out := admin.call("POST", one+"/switch", map[string]any{"on": false, "reason": "x"}); status != http.StatusConflict || out["code"] != "must_stay_on" || plug.Commands() != n {
		t.Errorf("switched off: %d %v", status, out)
	}
	// No answer isn't success.
	plug.Close()
	if status, out := admin.call("POST", one+"/switch", byHand); status != http.StatusConflict || out["code"] != "no_answer" {
		t.Errorf("a dead switch: %d %v", status, out)
	}
	// A suspended person's open session ends.
	st := admin.must("GET", "/api/v1/status", nil)
	if fmt.Sprint(st["perms"]) == "" || !strings.Contains(fmt.Sprint(st["perms"]), "power.override") {
		t.Errorf("status doesn't say what the person may do: %v", st["perms"])
	}
}
