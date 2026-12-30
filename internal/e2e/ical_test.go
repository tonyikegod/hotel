package e2e

import (
	"context"
	"hms/internal/cloud"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEdgeCalendarSync(t *testing.T) {
	var active, badSnapshot atomic.Bool
	active.Store(true)
	date := time.Now().AddDate(0, 0, 7)
	in, out := date.Format("2006-01-02"), date.AddDate(0, 0, 1).Format("2006-01-02")
	feed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n")
		if badSnapshot.Load() {
			io.WriteString(w, "METHOD:CANCEL\r\nBEGIN:VEVENT\r\nUID:one\r\nSTATUS:CANCELLED\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
			return
		}
		if active.Load() {
			io.WriteString(w, "BEGIN:VEVENT\r\nUID:one\r\nDTSTART;VALUE=DATE:"+date.Format("20060102")+"\r\nDTEND;VALUE=DATE:"+date.AddDate(0, 0, 1).Format("20060102")+"\r\nEND:VEVENT\r\n")
		}
		io.WriteString(w, "END:VCALENDAR\r\n")
	}))
	defer feed.Close()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{CalendarClient: feed.Client(), OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40), Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	dir := t.TempDir()
	pc := startEdge(t, dir, ts.URL, signup(t, ts.URL, "oceanview", "edge"))
	desk := &client{t: t, base: pc.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "201", "room_type_id": rt["id"], "active": true})
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "oceanview@example.com", "password": "owner-password"})["token"].(string)
	const api = "/owner/api/calendars"
	eventually(t, "room copied", func() bool { list, _ := owner.must("GET", api, nil)["rooms"].([]any); return len(list) == 1 })
	owner.must("POST", api, map[string]any{"room_id": room["id"], "channel": "Booking.com", "url": feed.URL})
	ctx := context.Background()
	for range 2 {
		s.SyncCalendars(ctx)
	}
	free := func(want int) {
		t.Helper()
		list, e := pc.srv.Hotel.FreeRoomsExcept(ctx, in, out, "")
		if e != nil || len(list) != want {
			t.Fatalf("free %v %v", list, e)
		}
	}
	free(0)
	// An individual cancellation message is not a complete snapshot. The
	// edge hotel must hold the last successfully imported reservation.
	badSnapshot.Store(true)
	s.SyncCalendars(ctx)
	free(0)
	feeds, _ := owner.must("GET", api, nil)["feeds"].([]any)
	if len(feeds) != 1 || feeds[0].(map[string]any)["status"] != "Check calendar format" {
		t.Fatalf("expected malformed feed status: %v", feeds)
	}
	badSnapshot.Store(false)
	pc.stop()
	active.Store(false)
	eventually(t, "offline", func() bool { return owner.must("GET", "/owner/api/status", nil)["online"] == false })
	s.SyncCalendars(ctx)
	pc = startEdge(t, dir, ts.URL, "")
	eventually(t, "online", func() bool { return owner.must("GET", "/owner/api/status", nil)["online"] == true })
	free(0)
	s.SyncCalendars(ctx)
	free(1)
	public := &client{t: t, base: ts.URL + "/h/oceanview"}
	public.must("POST", "/api/book", map[string]any{"room_type_id": rt["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Private Name", "phone": "08031234567"}})
	rotate := func() string {
		return owner.must("POST", api, map[string]any{"room_id": room["id"], "rotate": true})["link"].(string)
	}
	export := rotate()
	eventually(t, "booking in calendar", func() bool {
		res, e := http.Get(export)
		if e != nil {
			return false
		}
		defer res.Body.Close()
		v, _ := io.ReadAll(res.Body)
		return strings.Contains(string(v), "DTSTART;VALUE=DATE:"+date.Format("20060102")) && strings.Contains(string(v), "stay-") && !strings.Contains(string(v), "Private Name")
	})
	rotate()
	res, err := http.Get(export)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("old link still works")
	}
}

// When Booking.com sells dates an edge hotel already sold, the hotel PC saves
// the block, the desk sees a warning and the owner gets one Telegram alert.
func TestDoubleSaleAlertsOwner(t *testing.T) {
	tg := newFakeTelegram(t)
	date := time.Now().AddDate(0, 0, 9)
	in, out := date.Format("2006-01-02"), date.AddDate(0, 0, 2).Format("2006-01-02")
	feed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:clash\r\nDTSTART;VALUE=DATE:"+date.AddDate(0, 0, 1).Format("20060102")+"\r\nDTEND;VALUE=DATE:"+date.AddDate(0, 0, 3).Format("20060102")+"\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	}))
	defer feed.Close()
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{CalendarClient: feed.Client(), OTP: fakeCodes(t), DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, TelegramBot: "@TestHMSBot"})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	t.Cleanup(func() { ts.Close(); s.Close() })
	pc := startEdge(t, t.TempDir(), ts.URL, signup(t, ts.URL, "seaview", "edge"))
	desk := &client{t: t, base: pc.http.URL}
	desk.token = desk.must("POST", "/api/v1/auth/login", map[string]string{"username": "admin", "password": "admin-password"})["token"].(string)
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "305", "room_type_id": rt["id"], "active": true})
	booking := desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Kunle Ade", "phone": "08031234567"}})
	owner := &client{t: t, base: ts.URL}
	owner.token = owner.must("POST", "/owner/api/login", map[string]string{"email": "seaview@example.com", "password": "owner-password"})["token"].(string)
	owner.must("POST", "/owner/api/settings", map[string]any{"telegram_chat_id": "5550001"})
	const api = "/owner/api/calendars"
	eventually(t, "room copied", func() bool { list, _ := owner.must("GET", api, nil)["rooms"].([]any); return len(list) == 1 })
	owner.must("POST", api, map[string]any{"room_id": room["id"], "channel": "Booking.com", "url": feed.URL})
	ctx := context.Background()
	for range 3 {
		s.SyncCalendars(ctx)
	}
	eventually(t, "owner alerted", func() bool { return tg.count("Possible double booking: room 305") == 1 })
	if tg.count(booking["ref"].(string)) != 1 {
		t.Fatal("alert should name our booking")
	}
	notes := desk.must("GET", "/api/v1/notifications", nil)
	items, _ := notes["items"].([]any)
	found := 0
	for _, it := range items {
		if m, _ := it.(map[string]any); m["kind"] == "double_sale" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("desk warnings: %d", found)
	}
	time.Sleep(300 * time.Millisecond)
	if tg.count("Possible double booking") != 1 {
		t.Fatal("owner alerted more than once")
	}
}
