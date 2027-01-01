package e2e

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/edge"
	"hms/internal/tuya"
)

func TestRoomPower(t *testing.T) {
	const key = "0123456789abcdef"
	plug, err := tuya.StartFake("bf452fb1ea44e33c2cpap1", key, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password",
		PowerOffDelay: 200 * time.Millisecond, PowerSweepEvery: 200 * time.Millisecond, TuyaPort: plug.Port})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()

	desk := &client{t: t, base: web.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})

	// devices.json from the tinytuya wizard, as the old system used.
	devicesJSON := `[{"name":"Room 101 breaker","id":"bf452fb1ea44e33c2cpap1","key":"` + key + `","ip":"127.0.0.1",
		"version":"3.5","mapping":{"1":{"code":"switch_1","type":"Boolean"},"9":{"code":"countdown_1"}}}]`
	req, _ := http.NewRequest("POST", web.URL+"/api/v1/power/import", strings.NewReader(devicesJSON))
	req.Header.Set("Authorization", "Bearer "+desk.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("import: %v %v", err, resp.StatusCode)
	}
	list := desk.must("GET", "/api/v1/power", nil)["raw"].(string)
	if !strings.Contains(list, `"room_number":"101"`) || strings.Contains(list, key) || !strings.Contains(list, `"has_key":true`) {
		t.Fatalf("device list (must link room 101 and never show the key): %s", list)
	}

	// Walk-in: power comes on.
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": time.Now().Format("2006-01-02"),
		"check_out": time.Now().AddDate(0, 0, 1).Format("2006-01-02"), "guest": map[string]string{"name": "Femi", "phone": "0803"},
		"check_in_now": true, "deposit_kobo": 2000000, "deposit_method": "cash"})
	eventually(t, "power on at check-in", func() bool { return plug.On("1") })

	// Check-out: power goes off after the short delay.
	desk.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/check-out", map[string]any{})
	eventually(t, "power off after check-out", func() bool { return !plug.On("1") })

	// Someone switches the empty room's power on: it is reported.
	plug.Flip("1", true)
	eventually(t, "vacant room flagged", func() bool {
		return strings.Contains(desk.must("GET", "/api/v1/audit", nil)["raw"].(string), "power_on_vacant_room")
	})

	// Manual control from the screen.
	var id string
	for _, part := range strings.Split(list, ",") {
		if strings.HasPrefix(part, `[{"id":`) {
			id = strings.TrimPrefix(part, `[{"id":`)
		}
	}
	desk.must("POST", "/api/v1/power/"+id+"/switch", map[string]any{"on": false, "reason": "maintenance test"})
	if plug.On("1") {
		t.Fatal("manual off did not work")
	}
	if st := desk.must("POST", "/api/v1/power/"+id+"/check", nil); st["state"] != "off" {
		t.Fatalf("check: %v", st)
	}

	// The local key never goes into the change log (so never to the VPS).
	changes, _ := srv.Hotel.ChangesAfter(ctx, 0, 100000)
	for _, c := range changes {
		if c.Entity == "power_devices" && strings.Contains(string(c.Data), key) {
			t.Fatal("device key found in the change log")
		}
	}
}
