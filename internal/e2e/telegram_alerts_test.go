package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/edge"
	"hms/internal/tuya"
)

// silentOf reports, for the last message containing substr, whether it was
// sent without a sound.
func (f *fakeTelegram) silentOf(substr string) (silent, found bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.msgs) - 1; i >= 0; i-- {
		if strings.Contains(f.msgs[i], substr) {
			return f.silent[i], true
		}
	}
	return false, false
}

// quietNow is a quiet-hours window around the present moment in Lagos.
func quietNow() (string, string) {
	n := time.Now().In(lagosLoc())
	return n.Add(-time.Hour).Format("15:04"), n.Add(time.Hour).Format("15:04")
}

// Every alert that starts at the hotel, the owner's switches, and quiet
// hours, against the fake Telegram. A cloud-only hotel is used: its events
// go out as soon as they are saved.
func TestEveryHotelAlert(t *testing.T) {
	tg := newFakeTelegram(t)
	ts, _, _ := startEventsCloud(t, t.TempDir(), tg, 6*time.Hour)
	signup(t, ts.URL, "citylodge", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	staffURL := ts.URL + "/h/citylodge/staff"
	desk := login(t, staffURL, "admin", "owner-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Single", "rate_kobo": 1500000})
	var rooms []any
	for i := 1; i <= 4; i++ {
		rooms = append(rooms, desk.must("POST", "/api/v1/rooms", map[string]any{"number": fmt.Sprint(i), "room_type_id": rt["id"], "active": true})["id"])
	}
	day := func(n int) string { return time.Now().In(lagosLoc()).AddDate(0, 0, n).Format("2006-01-02") }
	sent := func(what, substr string) {
		t.Helper()
		eventually(t, what, func() bool { return tg.count(substr) == 1 })
	}

	// The owner sees every kind, with its default.
	al := owner.must("GET", "/owner/api/alerts", nil)
	kinds := map[string]bool{}
	for _, k := range al["kinds"].([]any) {
		m := k.(map[string]any)
		kinds[m["key"].(string)] = m["on"].(bool)
	}
	// Check every expected key, not just the number of entries. Two urgent
	// additions, hotel PC health and manual power, must both be enabled.
	wantKinds := []string{"refund", "transfer", "cancel_request", "guest_help", "message_failed", "offline", "hotel_pc", "power_tamper", "power_override", "device_unreachable", "booking", "payment", "check_in", "check_out", "late_checkout", "overstay", "low_stock", "housekeeping", "staff_login", "summary"}
	for _, key := range wantKinds {
		if on, ok := kinds[key]; !ok || on != (key != "staff_login") {
			t.Fatalf("unexpected default for alert %s: %v", key, al)
		}
	}
	if len(kinds) != len(wantKinds) || al["telegram_chat"] != true {
		t.Fatalf("alert kinds: %v", al)
	}

	// New booking at the desk, then check-in, payment, late check-out, check-out.
	b := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[0], "check_in": day(0), "check_out": day(1),
		"guest": map[string]any{"name": "Ada Obi", "phone": "+2348000000001"}})
	ref := b["ref"].(string)
	sent("desk booking", "New booking at the desk ("+ref+")")
	desk.must("POST", "/api/v1/bookings/"+ref+"/check-in", map[string]any{})
	sent("check-in", "Check-in ("+ref+")")
	desk.must("POST", "/api/v1/bookings/"+ref+"/folio", map[string]any{"kind": "payment", "method": "cash", "amount_kobo": 1500000})
	sent("payment", "Payment received ("+ref+")")
	if !strings.Contains(tg.last(), "₦15,000 by cash, taken by") {
		t.Fatalf("payment alert: %q", tg.last())
	}
	desk.must("POST", "/api/v1/settings/checkout", map[string]any{"checkout_time": "12:00", "late_fee_kobo": 500000})
	desk.must("POST", "/api/v1/bookings/"+ref+"/late-checkout", map[string]any{})
	sent("late check-out", "Late check-out charged ("+ref+")")
	desk.must("POST", "/api/v1/bookings/"+ref+"/check-out", map[string]any{"force": true}) // the late fee is still owed
	sent("check-out", "Check-out ("+ref+")")

	// A guest still in after their check-out date, found when yesterday is closed.
	over := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[1], "check_in": day(-2), "check_out": day(-1),
		"check_in_now": true, "guest": map[string]any{"name": "Bayo Ade", "phone": "+2348000000002"}})
	desk.must("POST", "/api/v1/day-close", map[string]any{"date": day(-1)})
	sent("overstay", "Still in after their check-out date")
	if !strings.Contains(tg.last(), "Room 2: Bayo Ade") {
		t.Fatalf("overstay alert: %q (booking %v)", tg.last(), over["ref"])
	}

	// Low stock: once, when the level is crossed, not on every sale after.
	item := desk.must("POST", "/api/v1/stock", map[string]any{"name": "Star lager", "unit": "bottle", "reorder_level": 12})
	desk.must("POST", "/api/v1/stock/"+fmt.Sprint(item["id"])+"/move", map[string]any{"kind": "receive", "qty": 24})
	desk.must("POST", "/api/v1/stock/"+fmt.Sprint(item["id"])+"/move", map[string]any{"kind": "issue", "qty": 13, "note": "Bar"})
	desk.must("POST", "/api/v1/stock/"+fmt.Sprint(item["id"])+"/move", map[string]any{"kind": "issue", "qty": 2, "note": "Bar"})
	sent("low stock", "Low stock: Star lager, 11 bottle left (reorder at 12)")
	time.Sleep(200 * time.Millisecond)
	if tg.count("Low stock") != 1 {
		t.Fatal("low stock alert repeated")
	}

	// A room put out of order.
	desk.must("POST", "/api/v1/rooms/"+fmt.Sprint(rooms[3])+"/housekeeping", map[string]any{"status": "out_of_order", "note": "AC broken"})
	sent("out of order", "Room 4 is out of order: AC broken")

	// Staff logins are off by default; the owner switches them on.
	login(t, staffURL, "admin", "owner-password")
	time.Sleep(300 * time.Millisecond)
	if tg.count("Staff login") != 0 {
		t.Fatal("staff login alert sent although it is off by default")
	}
	owner.must("POST", "/owner/api/alerts", map[string]any{"switches": map[string]bool{"staff_login": true, "check_in": false}})
	login(t, staffURL, "admin", "owner-password")
	sent("staff login", "Staff login: admin (admin)")

	// A switched-off alert is never sent.
	b2 := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": rooms[2], "check_in": day(0), "check_out": day(1),
		"check_in_now": true, "guest": map[string]any{"name": "Chidi Eze", "phone": "+2348000000003"}})
	time.Sleep(400 * time.Millisecond)
	if tg.count("Check-in ("+b2["ref"].(string)) != 0 {
		t.Fatal("a check-in alert was sent although check-ins are switched off")
	}

	// Quiet hours: alerts that are not urgent arrive silently.
	from, to := quietNow()
	owner.must("POST", "/owner/api/alerts", map[string]any{"switches": map[string]bool{}, "quiet_from": from, "quiet_to": to})
	desk.must("POST", "/api/v1/bookings/"+b2["ref"].(string)+"/check-out", map[string]any{"force": true})
	sent("check-out in quiet hours", "Check-out ("+b2["ref"].(string)+")")
	if silent, _ := tg.silentOf("Check-out (" + b2["ref"].(string)); !silent {
		t.Fatal("a non-urgent alert made a sound during quiet hours")
	}
	if silent, _ := tg.silentOf("Check-out (" + ref); silent {
		t.Fatal("an alert outside quiet hours was silent")
	}

	eventually(t, "owner sees a drained alert queue", func() bool {
		state := owner.must("GET", "/owner/api/alerts", nil)
		return state["waiting"] == float64(0) && state["missed"] == float64(0)
	})
	if tg.count("New booking at the desk ("+ref+")") != 1 {
		t.Fatal("original booking alert repeated")
	}

	// Bad settings are refused.
	for _, bad := range []map[string]any{{"switches": map[string]bool{"nonsense": true}}, {"quiet_from": "22:00"}, {"quiet_from": "25:00", "quiet_to": "07:00"}} {
		if status, _ := owner.call("POST", "/owner/api/alerts", bad); status != http.StatusBadRequest {
			t.Fatalf("bad alert settings %v accepted: %d", bad, status)
		}
	}
}

// The power alerts come from a hotel PC with a (fake) Tuya breaker. They are
// urgent: they make a sound even in quiet hours.
func TestPowerAlerts(t *testing.T) {
	const key = "0123456789abcdef"
	plug, err := tuya.StartFake("bf452fb1ea44e33c2cpap1", key, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	tg := newFakeTelegram(t)
	ts, _, _ := startEventsCloud(t, t.TempDir(), tg, 6*time.Hour)
	code := signup(t, ts.URL, "palmview", "edge")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "palmview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	from, to := quietNow()
	owner.must("POST", "/owner/api/alerts", map[string]any{"switches": map[string]bool{}, "quiet_from": from, "quiet_to": to})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, err := edge.New(ctx, edge.Config{DataDir: t.TempDir(), AdminPassword: "admin-password", CloudURL: ts.URL, PairCode: code,
		PollWait: pollWait, Client: &http.Client{Timeout: 5 * time.Second},
		PowerOffDelay: 200 * time.Millisecond, PowerSweepEvery: 200 * time.Millisecond, TuyaPort: plug.Port})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start(ctx)
	web := httptest.NewServer(srv)
	defer web.Close()
	defer srv.Close()
	desk := login(t, web.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Standard", "rate_kobo": 2000000})
	desk.must("POST", "/api/v1/rooms", map[string]any{"number": "101", "room_type_id": rt["id"], "active": true})
	devicesJSON := `[{"name":"Room 101 breaker","id":"bf452fb1ea44e33c2cpap1","key":"` + key + `","ip":"127.0.0.1",
		"version":"3.5","mapping":{"1":{"code":"switch_1","type":"Boolean"}}}]`
	req, _ := http.NewRequest("POST", web.URL+"/api/v1/power/import", strings.NewReader(devicesJSON))
	req.Header.Set("Authorization", "Bearer "+desk.token)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("import: %v %v", err, resp)
	}

	// Someone switches on the power of an empty room.
	plug.Flip("1", true)
	eventually(t, "power tamper alert", func() bool { return tg.count("POWER ON IN AN EMPTY ROOM. Room 101") == 1 })
	if silent, _ := tg.silentOf("POWER ON"); silent {
		t.Fatal("an urgent alert was silent in quiet hours")
	}

	// A staff override is reported to the owner with the reason, urgently.
	var id string
	list := desk.must("GET", "/api/v1/power", nil)["raw"].(string)
	if i := strings.Index(list, `"id":`); i >= 0 {
		id = strings.SplitN(list[i+5:], ",", 2)[0]
	}
	if id == "" {
		t.Fatal("power device missing")
	}
	desk.must("POST", "/api/v1/power/"+id+"/switch", map[string]any{"on": false, "reason": "maintenance inspection"})
	eventually(t, "manual power alert", func() bool { return tg.count("MANUAL POWER REQUEST.") == 1 })
	if silent, found := tg.silentOf("maintenance inspection"); !found || silent {
		t.Fatal("manual power alert did not include its reason or was silent")
	}

	// The breaker stops answering.
	plug.Close()
	desk.call("POST", "/api/v1/power/"+id+"/check", map[string]any{})
	desk.call("POST", "/api/v1/power/"+id+"/check", map[string]any{})
	eventually(t, "device unreachable alert", func() bool { return tg.count("Power device not answering: Room 101 breaker") == 1 })
	time.Sleep(300 * time.Millisecond)
	if tg.count("Power device not answering") != 1 {
		t.Fatal("unreachable alert repeated while the device stays down")
	}
}

// The test buttons on the owner dashboard (from T25).
func TestOwnerTestMessages(t *testing.T) {
	var mu sync.Mutex
	var texts []string
	termii := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		texts = append(texts, m["to"]+" "+m["sms"])
		mu.Unlock()
		w.Write([]byte(`{"message_id":"1","message":"Successfully Sent"}`))
	}))
	defer termii.Close()
	smtpSrv := newFakeSMTP(t)
	host, port, _ := net.SplitHostPort(smtpSrv.addr)
	tg := newFakeTelegram(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		SMS:      &cloud.Termii{APIKey: "TK", Sender: "HMS", Channel: "dnd", BaseURL: termii.URL},
		Mail:     &cloud.Mailer{Host: host, Port: port, User: "u", Pass: "p", From: "alerts@hms.test"},
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	signup(t, ts.URL, "citylodge", "cloud")
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "citylodge@example.com", "password": "owner-password"})["token"].(string)

	if al := owner.must("GET", "/owner/api/alerts", nil); al["email"] != true || al["sms"] != true || al["sms_ok"] != true || al["telegram_chat"] != false {
		t.Fatalf("channels: %v", al)
	}
	if r := owner.must("POST", "/owner/api/test-email", nil); r["to"] != "citylodge@example.com" {
		t.Fatalf("test email: %v", r)
	}
	smtpSrv.mu.Lock()
	gotMail := len(smtpSrv.mail) == 1 && strings.Contains(smtpSrv.mail[0], "Email is working")
	smtpSrv.mu.Unlock()
	if !gotMail {
		t.Fatal("test email not received")
	}
	if r := owner.must("POST", "/owner/api/test-sms", nil); r["to"] == "" {
		t.Fatalf("test sms: %v", r)
	}
	mu.Lock()
	gotSMS := len(texts) == 1 && strings.Contains(texts[0], "HMS test SMS for Hotel citylodge")
	mu.Unlock()
	if !gotSMS {
		t.Fatalf("test SMS: %v", texts)
	}
	// Telegram uses the existing test button once a chat is set.
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	owner.must("POST", "/owner/api/telegram-test", nil)
	if tg.count("Alerts are working") != 1 {
		t.Fatal("telegram test not received")
	}
}
