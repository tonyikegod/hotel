package e2e

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"hms/internal/cloud"
)

// T126: sold-out dates show when a room is free again; a guest can ask the
// Telegram bot to tell them, and is told once when a room frees up.
func TestFullyBookedAndTelegramWait(t *testing.T) {
	tg := newFakeTelegram(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.Start()
	s, err := cloud.New(cloud.Config{OTP: fakeCodes(t),
		DataDir: t.TempDir(), PublicURL: ts.URL, Secret: strings.Repeat("s", 40),
		Lease: lease, PollWait: pollWait, RPCTimeout: 3 * time.Second, DeliveryEvery: time.Hour,
		Telegram: &cloud.Telegram{Token: "TOKEN", BaseURL: tg.srv.URL}, TelegramBot: "@TestHMSBot",
		WaitEvery: 100 * time.Millisecond, TelegramWait: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = s
	ctx, cancel := context.WithCancel(context.Background())
	s.Start(ctx)
	t.Cleanup(func() { cancel(); ts.Close(); s.Close() })

	signup(t, ts.URL, "fullhouse", "cloud")
	staff := staffLogin(t, ts.URL+"/h/fullhouse/staff", "admin", "owner-password")
	rt := staff.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 3000000, "sell_online": true})
	room := staff.must("POST", "/api/v1/rooms", map[string]any{"number": "1", "room_type_id": rt["id"], "active": true})

	today := time.Now().In(time.FixedZone("WAT", 3600))
	in := today.AddDate(0, 0, 10).Format("2006-01-02")
	out := today.AddDate(0, 0, 12).Format("2006-01-02")
	free := today.AddDate(0, 0, 12).Format("2006-01-02")
	b := staff.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": in, "check_out": out,
		"guest": map[string]any{"name": "Ada", "phone": "08030000001"}})

	page := getPage(t, ts.URL+"/h/fullhouse/?check_in="+in+"&check_out="+today.AddDate(0, 0, 11).Format("2006-01-02"))
	start := "https://t.me/TestHMSBot?start=w"
	for _, want := range []string{"Fully booked for", "Your full stay can start from", "?check_in=" + free, "Free again from", start} {
		if !strings.Contains(page, want) {
			t.Errorf("sold-out page lacks %q", want)
		}
	}
	i := strings.Index(page, start)
	code := page[i+len("https://t.me/TestHMSBot?start="):]
	code = code[:strings.IndexAny(code, `"&`)]

	// The guest opens the bot with the code; the bot records the wait.
	tg.say(5550001, "/start "+code)
	eventually(t, "bot confirms the wait", func() bool { return tg.count("I'll message you when") == 1 })
	time.Sleep(300 * time.Millisecond)
	if tg.count("Good news") != 0 {
		t.Fatal("told while still full")
	}
	// The booking is cancelled: the guest is told once, with the link.
	staff.must("POST", "/api/v1/bookings/"+b["ref"].(string)+"/cancel", map[string]any{"reason": "changed plans"})
	eventually(t, "guest told the room is free", func() bool { return tg.count("Good news: a room is free at Hotel fullhouse") == 1 })
	time.Sleep(300 * time.Millisecond)
	if n := tg.count("Good news"); n != 1 {
		t.Fatalf("told %d times", n)
	}
	if tg.count("/h/fullhouse/?check_in="+in) != 1 {
		t.Fatal("the message carries the booking link")
	}
	tg.say(5550001, "/stop")
	eventually(t, "stop answered", func() bool { return tg.count("not waiting for any rooms") == 1 })
}
