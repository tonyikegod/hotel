package e2e

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/edge"
	"hms/internal/tuya"
)

// Room all-off, switching several devices together, device types at
// check-out, and a schedule, with three fake devices sharing one port.
func TestPowerAllOffBulkTypesAndSchedule(t *testing.T) {
	const key = "0123456789abcdef"
	ac, err := tuya.StartFake("dev-ac-101", key, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer ac.Close()
	port := fmt.Sprint(ac.Port)
	lights, err := tuya.StartFakeOn("127.0.0.2:"+port, "dev-lights-101", key, "3.5")
	if err != nil {
		t.Skipf("this machine cannot listen on 127.0.0.2: %v", err)
	}
	defer lights.Close()
	corridor, err := tuya.StartFakeOn("127.0.0.3:"+port, "dev-corridor", key, "3.5")
	if err != nil {
		t.Skipf("this machine cannot listen on 127.0.0.3: %v", err)
	}
	defer corridor.Close()

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: dir, AdminPassword: "admin-password", TuyaPort: ac.Port,
		PowerOffDelay: 100 * time.Millisecond, PowerSweepEvery: 150 * time.Millisecond, ScheduleEvery: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	pc := &powerPC{srv: srv, web: httptest.NewServer(srv), ctx: ctx, end: cancel}
	t.Cleanup(pc.stop)
	desk := login(t, pc.web.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	devicesJSON := `[
	  {"name":"Room 101 AC","id":"dev-ac-101","key":"` + key + `","ip":"127.0.0.1","version":"3.5","mapping":{"1":{"code":"switch_1"}}},
	  {"name":"Room 101 lights","id":"dev-lights-101","key":"` + key + `","ip":"127.0.0.2","version":"3.5","mapping":{"1":{"code":"switch_1"}}},
	  {"name":"Corridor lights","id":"dev-corridor","key":"` + key + `","ip":"127.0.0.3","version":"3.5","mapping":{"1":{"code":"switch_1"}}}]`
	req, _ := http.NewRequest("POST", pc.web.URL+"/api/v1/power/import", strings.NewReader(devicesJSON))
	req.Header.Set("Authorization", "Bearer "+desk.token)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("import: %v %v", err, resp)
	}
	ids := map[string]any{}
	kinds := map[string]string{}
	devs, _ := pc.srv.Hotel.ListPowerDevices(context.Background())
	for _, d := range devs {
		ids[d.Name], kinds[d.Name] = d.ID, d.Kind
	}
	if kinds["Room 101 AC"] != "ac" || kinds["Room 101 lights"] != "lights" || kinds["Corridor lights"] != "lights" {
		t.Fatalf("types guessed from names: %v", kinds)
	}

	// Room all-off: every device in the room, at once from the screen.
	ac.Flip("1", true)
	lights.Flip("1", true)
	res := desk.must("POST", "/api/v1/power/rooms/"+fmt.Sprint(room["id"])+"/off", map[string]any{"reason": "maintenance test"})["raw"].(string)
	if ac.On("1") || lights.On("1") || strings.Count(res, `"ok":true`) != 2 {
		t.Fatalf("room all-off: %s (ac %v, lights %v)", res, ac.On("1"), lights.On("1"))
	}
	if !strings.Contains(desk.must("GET", "/api/v1/audit", nil)["raw"].(string), "2 of 2 devices switched off") {
		t.Fatal("room all-off not in the activity log")
	}

	// Several devices together.
	desk.must("POST", "/api/v1/power/bulk", map[string]any{"ids": []any{ids["Room 101 AC"], ids["Corridor lights"]}, "on": true, "reason": "maintenance test"})
	if !ac.On("1") || !corridor.On("1") || lights.On("1") {
		t.Fatal("bulk on switched the wrong devices")
	}
	desk.must("POST", "/api/v1/power/bulk", map[string]any{"ids": []any{ids["Room 101 AC"], ids["Corridor lights"]}, "on": false, "reason": "maintenance test"})
	if status, _ := desk.call("POST", "/api/v1/power/bulk", map[string]any{"ids": []any{}, "on": true, "reason": "maintenance test"}); status != http.StatusBadRequest {
		t.Fatalf("empty bulk: %d", status)
	}

	// Check-out switches off only the chosen types: AC off, lights left on,
	// and the lights left on are not reported as tamper.
	desk.must("POST", "/api/v1/settings/power", map[string]any{"checkout_off": []string{"ac"}})
	day := time.Now().In(lagosLoc())
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": day.Format("2006-01-02"),
		"check_out": day.AddDate(0, 0, 1).Format("2006-01-02"), "check_in_now": true,
		"guest": map[string]any{"name": "Femi", "phone": "+2348000000000"}})
	eventually(t, "power on at check-in", func() bool { return ac.On("1") && lights.On("1") })
	desk.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/check-out", map[string]any{"force": true})
	eventually(t, "AC off after check-out", func() bool { return !ac.On("1") })
	time.Sleep(500 * time.Millisecond)
	if !lights.On("1") {
		t.Fatal("lights were switched off although only AC was chosen")
	}
	if len(openOf(incidents(t, desk), "tamper")) != 0 {
		t.Fatal("lights the hotel chose to leave on were reported as tamper")
	}

	// A schedule whose on time has just passed in hotel time switches the
	// corridor lights on, once: switched off by hand, they stay off.
	now := time.Now().In(lagosLoc())
	desk.must("POST", "/api/v1/power/schedules", map[string]any{"device_id": ids["Corridor lights"],
		"on_at": now.Add(-time.Minute).Format("15:04"), "off_at": now.Add(3 * time.Hour).Format("15:04"), "enabled": true})
	eventually(t, "schedule switched the corridor on", func() bool { return corridor.On("1") })
	desk.must("POST", "/api/v1/power/"+fmt.Sprint(ids["Corridor lights"])+"/switch", map[string]any{"on": false, "reason": "maintenance test"})
	time.Sleep(500 * time.Millisecond)
	if corridor.On("1") {
		t.Fatal("the schedule switched the corridor on again after it was switched off by hand")
	}
	if list := desk.must("GET", "/api/v1/power/schedules", nil)["raw"].(string); !strings.Contains(list, `"last_fired":"`) {
		t.Fatalf("schedule not marked as fired: %s", list)
	}
}
