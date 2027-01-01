package cloud

import (
	"context"
	"strings"
	"testing"
	"time"
)

// An owner is told once that the hotel computer has a trouble, and once that
// it is over, also when the platform restarts in between.
func TestHotelComputerTroublesAreToldOnceAndEnd(t *testing.T) {
	s, bot := outboxServer(t, nil, nil)
	ctx := context.Background()
	s.control.db.Exec(`UPDATE tenants SET mode='edge' WHERE id=7`)
	s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,telegram_chat_id,created_at) VALUES(8,'other','Other','edge','owner8','2026-01-01T00:00:00Z')`)
	inn, _ := s.control.TenantByID(ctx, 7)
	other, _ := s.control.TenantByID(ctx, 8)
	tell := func() {
		t.Helper()
		if err := s.tellTroubles(ctx, []Tenant{inn, other}); err != nil {
			t.Fatal(err)
		}
	}
	older := func() {
		s.control.db.Exec(`UPDATE hotel_troubles SET since=? WHERE told_at=''`, stamp(time.Now().Add(-11*time.Minute)))
	}
	s.hub.Touch(7)
	s.hub.Touch(8)
	s.noteTroubles(ctx, inn, "disk,copy,<script>,disk,nonsense")
	if got := s.ownerTroubles(ctx, inn); len(got) != 2 || got[0].Text == "" {
		t.Fatalf("%+v", got)
	}
	if got := s.ownerTroubles(ctx, other); len(got) != 0 {
		t.Fatalf("another hotel sees them: %+v", got)
	}
	tell()
	time.Sleep(100 * time.Millisecond)
	if got := bot.list(); len(got) != 0 {
		t.Fatalf("a trouble of a moment isn't told: %v", got)
	}
	older()
	tell()
	tell()
	s.troubled = nil // a restart
	s.noteTroubles(ctx, inn, "copy,disk")
	tell()
	got := strings.Join(bot.wait(t, "two troubles", 2), "\n")
	time.Sleep(100 * time.Millisecond)
	if len(bot.list()) != 2 || !strings.Contains(got, "nearly full") || !strings.Contains(got, "not reaching ghms.ng") || strings.Contains(got, "owner8") {
		t.Fatalf("%v", bot.list())
	}
	if c := s.computersCheck(ctx, time.Now()); c.State != "warn" || !strings.Contains(c.Text, "Disk nearly full: Inn") || !strings.Contains(c.Text, "2 of 2 connected") {
		t.Errorf("%+v", c)
	}
	s.noteTroubles(ctx, inn, "copy")
	s.noteTroubles(ctx, inn, "copy")
	if all := bot.wait(t, "the disk is well", 3); !strings.Contains(all[2], "enough space again") {
		t.Error(all)
	}
	s.noteTroubles(ctx, inn, "")
	bot.wait(t, "the copy is well", 4)
	if got := s.ownerTroubles(ctx, inn); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if c := s.computersCheck(ctx, time.Now()); c.State != "ok" {
		t.Errorf("%+v", c)
	}
	// Over before anybody was told: nothing to say.
	s.noteTroubles(ctx, inn, "disk")
	s.noteTroubles(ctx, inn, "")
	time.Sleep(100 * time.Millisecond)
	if got := bot.list(); len(got) != 4 {
		t.Errorf("%v", got)
	}
}

// The platform's own warnings wait for Telegram, aren't repeated by a
// restart, and end with a word that it is over.
func TestHealthWarningsLastAndEnd(t *testing.T) {
	s, bot := outboxServer(t, nil, nil)
	ctx := context.Background()
	t.Setenv("HMS_ADMIN_CHAT_ID", "platform")
	clock := time.Now()
	s.cfg.Now = func() time.Time { return clock }
	look := func(state string) {
		t.Helper()
		if err := s.tellHealth(ctx, []check{{"Space on the server", state, "Some words."}}); err != nil {
			t.Fatal(err)
		}
	}
	bot.set(func(string, string) (int, string) { return 502, "" }) // Telegram is down
	look("bad")
	eventuallyTrue(t, "a first try", func() bool { bot.mu.Lock(); defer bot.mu.Unlock(); return bot.tries > 0 })
	if alertsIn(t, s.control.db, "waiting") != 1 {
		t.Fatal("the warning was lost with Telegram")
	}
	bot.set(nil)
	s.control.db.Exec(`UPDATE alert_outbox SET next_at='2000-01-01T00:00:00Z'`)
	bot.wait(t, "the warning", 1)
	for range 5 {
		clock = clock.Add(5 * time.Minute)
		look("bad") // as after a restart: all it knows is in the database
	}
	look("warn")
	clock = clock.Add(5 * time.Minute)
	look("bad") // it came and went
	look("warn")
	clock = clock.Add(5 * time.Minute)
	look("warn")
	time.Sleep(100 * time.Millisecond)
	if got := bot.list(); len(got) != 1 {
		t.Fatalf("repeated: %v", got)
	}
	clock = clock.Add(6 * time.Minute)
	look("ok")
	look("ok")
	if got := bot.wait(t, "it is over", 2); !strings.Contains(got[1], "no longer in trouble") {
		t.Error(got)
	}
	look("bad")
	bot.wait(t, "a new trouble", 3)
	clock = clock.Add(25 * time.Hour)
	look("bad")
	bot.wait(t, "still there a day later", 4)
	time.Sleep(100 * time.Millisecond)
	if got := bot.list(); len(got) != 4 {
		t.Errorf("%v", got)
	}
}

// Telling the platform never holds up the page that caused it.
func TestTellingThePlatformNeverWaits(t *testing.T) {
	s, bot := outboxServer(t, nil, nil)
	t.Setenv("HMS_ADMIN_CHAT_ID", "platform")
	over := make(chan struct{})
	defer close(over)
	bot.set(func(string, string) (int, string) { <-over; return 0, "" })
	began := time.Now()
	for range 3 {
		s.notifyPlatform(context.Background(), "A claim is waiting.")
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("waited %v for Telegram", took)
	}
	if alertsIn(t, s.control.db, "waiting") != 3 {
		t.Error("all three are kept")
	}
}
