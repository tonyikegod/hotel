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
	"hms/internal/hotel"
	"hms/internal/tuya"
)

type powerPC struct {
	srv *edge.Server
	web *httptest.Server
	ctx context.Context
	end context.CancelFunc
}

func startPowerPC(t *testing.T, dir string, port int) *powerPC {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	srv, err := edge.New(ctx, edge.Config{DataDir: dir, AdminPassword: "admin-password", TuyaPort: port,
		PowerOffDelay: 100 * time.Millisecond, PowerSweepEvery: 150 * time.Millisecond, CleaningAllowance: 700 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	p := &powerPC{srv: srv, web: httptest.NewServer(srv), ctx: ctx, end: cancel}
	t.Cleanup(p.stop)
	return p
}

func (p *powerPC) stop() {
	p.end()
	p.web.Close()
	p.srv.Close()
}

func (p *powerPC) events(kind string) int {
	ev, _ := p.srv.Hotel.EventsAfter(context.Background(), 0, 1000)
	n := 0
	for _, e := range ev {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func incidents(t *testing.T, c *client) []map[string]any {
	t.Helper()
	res := c.must("GET", "/api/v1/power/incidents", nil)
	var out []map[string]any
	for _, i := range res["incidents"].([]any) {
		out = append(out, i.(map[string]any))
	}
	return out
}

func openOf(list []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, i := range list {
		if i["kind"] == kind && i["resolved_at"] == nil {
			out = append(out, i)
		}
	}
	return out
}

func TestPowerIncidentsAndCleaning(t *testing.T) {
	const key = "0123456789abcdef"
	plug, err := tuya.StartFake("bf452fb1ea44e33c2cpap1", key, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	dir := t.TempDir()
	pc := startPowerPC(t, dir, plug.Port)
	desk := login(t, pc.web.URL, "admin", "admin-password")
	desk.must("POST", "/api/v1/settings/power", map[string]any{"checkout_off": []string{"ac", "lights", "socket", "other"}, "auto_correct": false})
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	devicesJSON := `[{"name":"Room 101 breaker","id":"bf452fb1ea44e33c2cpap1","key":"` + key + `","ip":"127.0.0.1",
		"version":"3.5","mapping":{"1":{"code":"switch_1","type":"Boolean"}}}]`
	req, _ := http.NewRequest("POST", pc.web.URL+"/api/v1/power/import", strings.NewReader(devicesJSON))
	req.Header.Set("Authorization", "Bearer "+desk.token)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("import: %v %v", err, resp)
	}
	if _, err := pc.srv.Hotel.CreateStaff(context.Background(), "bisi", "bisi-password", "housekeeping"); err != nil {
		t.Fatal(err)
	}
	hk := login(t, pc.web.URL, "bisi", "bisi-password")
	devID := fmt.Sprint(desk.must("GET", "/api/v1/power", nil)["raw"].(string)[len(`[{"id":`):][:1])

	// 1. Cleaning allowance: on for a while, no tamper meanwhile, then off by itself.
	hk.must("POST", "/api/v1/power/rooms/"+fmt.Sprint(room["id"])+"/cleaning", map[string]any{})
	if status, _ := hk.call("POST", "/api/v1/power/rooms/"+fmt.Sprint(room["id"])+"/cleaning", map[string]any{}); status != http.StatusConflict {
		t.Fatalf("second cleaning allowance: %d", status)
	}
	eventually(t, "power on for cleaning", func() bool { return plug.On("1") })
	if status, _ := hk.call("POST", "/api/v1/power/"+devID+"/switch", map[string]any{"on": true}); status != http.StatusForbidden {
		t.Fatalf("housekeeping switched a device directly: %d", status)
	}
	time.Sleep(400 * time.Millisecond) // several sweeps while cleaning
	if len(openOf(incidents(t, hk), "tamper")) != 0 {
		t.Fatal("cleaning power was treated as tamper")
	}
	eventually(t, "cleaning power off by itself", func() bool { return !plug.On("1") })
	if res := hk.must("GET", "/api/v1/power/incidents", nil); len(res["cleaning"].([]any)) != 0 {
		t.Fatalf("allowance still running: %v", res["cleaning"])
	}

	// 2. Someone switches it on again: a tamper incident, alerted once.
	plug.Flip("1", true)
	eventually(t, "tamper incident", func() bool { return len(openOf(incidents(t, desk), "tamper")) == 1 })
	time.Sleep(500 * time.Millisecond)
	if n := pc.events(hotel.EventPowerTamper); n != 1 || len(openOf(incidents(t, desk), "tamper")) != 1 {
		t.Fatalf("tamper alerted %d times", n)
	}
	// Resolved when the power goes off.
	plug.Flip("1", false)
	eventually(t, "tamper resolved by power off", func() bool {
		list := incidents(t, desk)
		return len(openOf(list, "tamper")) == 0 && list[0]["resolved_by"] == "power went off"
	})

	// 3. Staff resolve one while the power stays on: no new incident until
	// the power has been off.
	plug.Flip("1", true)
	eventually(t, "second tamper", func() bool { return len(openOf(incidents(t, desk), "tamper")) == 1 })
	id := fmt.Sprint(openOf(incidents(t, desk), "tamper")[0]["id"])
	if status, _ := hk.call("POST", "/api/v1/power/incidents/"+id+"/resolve", map[string]any{}); status != http.StatusForbidden {
		t.Fatalf("housekeeping resolved an incident: %d", status)
	}
	desk.must("POST", "/api/v1/power/incidents/"+id+"/resolve", map[string]any{"note": "electrician at work"})
	time.Sleep(500 * time.Millisecond)
	if len(openOf(incidents(t, desk), "tamper")) != 0 || pc.events(hotel.EventPowerTamper) != 2 {
		t.Fatal("reopened while the power stayed on after staff resolved it")
	}

	// 4. A guest checks in: any tamper incident for the room is resolved.
	plug.Flip("1", false)
	time.Sleep(400 * time.Millisecond)
	plug.Flip("1", true)
	eventually(t, "third tamper", func() bool { return len(openOf(incidents(t, desk), "tamper")) == 1 })
	day := time.Now().In(lagosLoc())
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": day.Format("2006-01-02"),
		"check_out": day.AddDate(0, 0, 1).Format("2006-01-02"), "check_in_now": true,
		"guest": map[string]any{"name": "Femi", "phone": "+2348000000000"}})
	eventually(t, "tamper resolved by check-in", func() bool {
		list := incidents(t, desk)
		return len(openOf(list, "tamper")) == 0 && list[0]["resolved_by"] == "guest checked in"
	})

	// 5. The breaker stops answering: unreachable after 3 failed checks, once.
	plug.Close()
	eventually(t, "unreachable incident", func() bool { return len(openOf(incidents(t, desk), "unreachable")) == 1 })
	if !strings.Contains(desk.must("GET", "/api/v1/power", nil)["raw"].(string), `"health":"unreachable"`) {
		t.Fatal("device not marked unreachable")
	}
	time.Sleep(500 * time.Millisecond)
	if n := pc.events(hotel.EventDeviceUnreachable); n != 1 {
		t.Fatalf("unreachable alerted %d times", n)
	}

	// 6. The hotel PC restarts: the open incident is remembered, no new alert.
	pc.stop()
	pc2 := startPowerPC(t, dir, plug.Port)
	time.Sleep(700 * time.Millisecond)
	if n := pc2.events(hotel.EventDeviceUnreachable); n != 1 {
		t.Fatalf("after a restart, unreachable alerted %d times", n)
	}
}
