package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// alertBot is a Telegram that does as each test says.
type alertBot struct {
	*httptest.Server
	mu     sync.Mutex
	got    []string // "chat text", those it took
	tries  int
	open   int
	most   int
	answer func(chat, text string) (code int, body string) // code 0: takes it
}

func newAlertBot(t *testing.T) *alertBot {
	b := &alertBot{}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			Chat string `json:"chat_id"`
			Text string `json:"text"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		b.mu.Lock()
		b.tries++
		b.open++
		b.most = max(b.most, b.open)
		answer := b.answer
		b.mu.Unlock()
		code, body := 0, ""
		if answer != nil {
			code, body = answer(m.Chat, m.Text)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.open--
		if code != 0 {
			w.WriteHeader(code)
			io.WriteString(w, body)
			return
		}
		b.got = append(b.got, m.Chat+" "+m.Text)
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *alertBot) set(f func(chat, text string) (int, string)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.answer = f
}

func (b *alertBot) list() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.got)
}

func (b *alertBot) wait(t *testing.T, what string, n int) []string {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if l := b.list(); len(l) >= n {
			return l
		}
	}
	t.Fatalf("%s: got %v, want %d", what, b.list(), n)
	return nil
}

func alertDB(t *testing.T) *sql.DB {
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.close() })
	return c.db
}

func (b *alertBot) alerter(db *sql.DB) *alerter {
	bot := botSettings{Telegram: &Telegram{Token: "test", BaseURL: b.URL, Client: b.Client()}}
	return newAlerter(db, func() botSettings { return bot }, slog.New(slog.DiscardHandler))
}

func alertsIn(t *testing.T, db *sql.DB, status string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT count(*) FROM alert_outbox WHERE status = ?`, status).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func eventuallyTrue(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

// A slow Telegram request for one hotel must not block deliveries to all
// other hotels. For one recipient, outage and restoration must stay ordered.
func TestOwnerAlertDeliveryIsolation(t *testing.T) {
	b, release := newAlertBot(t), make(chan struct{})
	b.set(func(chat, text string) (int, string) {
		if text == "outage" {
			<-release
		}
		return 0, ""
	})
	a := b.alerter(alertDB(t))
	defer a.close()
	a.put(ownerNote{chat: "1", text: "outage"})
	a.put(ownerNote{chat: "1", text: "restored"})
	for i := range 5 {
		a.put(ownerNote{chat: fmt.Sprint(i + 2), text: "other hotel"})
	}
	for _, m := range b.wait(t, "the other hotels", 5) {
		if !strings.HasSuffix(m, "other hotel") {
			t.Fatalf("%q overtook a message before it", m)
		}
	}
	close(release)
	if l := b.wait(t, "the slow chat", 7); l[5] != "1 outage" || l[6] != "1 restored" {
		t.Fatalf("out of order: %v", l[5:])
	}
}

// 600 alerts for one busy hotel: another hotel's goes out at once, at most
// alertSenders requests are open, and no chat has more than alertsWait.
func TestOneBusyHotelDoesNotHoldUpOthers(t *testing.T) {
	b := newAlertBot(t)
	b.set(func(string, string) (int, string) { time.Sleep(3 * time.Millisecond); return 0, "" })
	db := alertDB(t)
	a := b.alerter(db)
	defer a.close()
	stopped := newStopped(db, a)
	for i := range 600 {
		stopped.put(ownerNote{chat: "busy", text: fmt.Sprint(i)})
	}
	if n := alertsIn(t, db, "waiting") + alertsIn(t, db, "sent"); n < alertsWait || n > 600 {
		t.Fatalf("%d kept", n)
	}
	a.put(ownerNote{chat: "quiet", text: "power on in room 4"})
	eventuallyTrue(t, "the quiet hotel's alert", func() bool { return slices.Contains(b.list(), "quiet power on in room 4") })
	if l := b.list(); len(l) > 200 {
		t.Errorf("the quiet hotel waited behind %d others", len(l))
	}
	eventuallyTrue(t, "everything sent", func() bool { return alertsIn(t, db, "waiting") == 0 })
	b.mu.Lock()
	defer b.mu.Unlock()
	last := -1
	for _, m := range b.got {
		var n int
		if _, err := fmt.Sscanf(m, "busy %d", &n); err == nil {
			if n <= last {
				t.Fatalf("%d came after %d", n, last)
			}
			last = n
		}
	}
	if b.most > alertSenders {
		t.Errorf("%d requests at once", b.most)
	}
}

// newStopped queues without waking the sender, as a burst would.
func newStopped(db *sql.DB, a *alerter) *alerter {
	return &alerter{db: db, bot: a.bot, log: a.log, wake: make(chan struct{}, 1)}
}

// What waits when the VPS stops goes out after it starts, once, and in order;
// what was sent isn't sent again; the same thing is only queued once.
func TestOwnerAlertsSurviveARestart(t *testing.T) {
	b, db := newAlertBot(t), alertDB(t)
	b.set(func(_, text string) (int, string) {
		if text == "first" {
			return 0, ""
		}
		return 502, "gateway"
	})
	a := b.alerter(db)
	a.put(ownerNote{chat: "1", dedupe: "x|1", text: "first"})
	b.wait(t, "the first", 1)
	a.put(ownerNote{chat: "1", dedupe: "x|2", text: "offline"})
	a.put(ownerNote{chat: "1", dedupe: "x|2", text: "offline"})
	a.put(ownerNote{chat: "1", dedupe: "x|3", text: "online"})
	eventuallyTrue(t, "a failed try", func() bool {
		var n int
		// Answered, not only taken to be sent: a request on its way at the
		// stop may still be accepted, and is then rightly sent again.
		db.QueryRow(`SELECT count(*) FROM alert_outbox WHERE attempts > 0 AND status = 'waiting' AND last_error != 'awaiting reply'`).Scan(&n)
		return n == 1
	})
	a.close()

	b.set(nil)
	db.Exec(`UPDATE alert_outbox SET next_at = ? WHERE status = 'waiting'`, stamp(time.Now())) // the wait is over
	a = b.alerter(db)
	defer a.close()
	a.put(ownerNote{chat: "1", dedupe: "x|1", text: "first"})
	if l := b.wait(t, "the rest", 3); !slices.Equal(l, []string{"1 first", "1 offline", "1 online"}) {
		t.Fatalf("%v", l)
	}
	time.Sleep(100 * time.Millisecond)
	if l := b.list(); len(l) != 3 {
		t.Fatalf("sent again: %v", l)
	}
	var kept string
	db.QueryRow(`SELECT group_concat(text, '') FROM alert_outbox`).Scan(&kept)
	if kept != "" {
		t.Errorf("the words of sent messages were kept: %q", kept)
	}
}

// Stopping in the middle of a send leaves the message for next time.
func TestStoppingWhileSendingKeepsTheAlert(t *testing.T) {
	b, db := newAlertBot(t), alertDB(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	b.set(func(string, string) (int, string) { started <- struct{}{}; <-release; return 0, "" })
	a := b.alerter(db)
	a.put(ownerNote{chat: "1", text: "refund needed"})
	<-started
	a.close()
	close(release)
	if n := alertsIn(t, db, "waiting"); n != 1 {
		t.Fatalf("%d waiting after stopping", n)
	}
}

// Telegram's own words decide: a chat that blocked the bot is given up at
// once, "wait" stops everything for that long, and silence is tried again.
func TestTelegramRefusals(t *testing.T) {
	b, db := newAlertBot(t), alertDB(t)
	b.set(func(chat, _ string) (int, string) {
		switch chat {
		case "blocked":
			return 403, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`
		case "gone":
			return 400, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
		}
		return 0, ""
	})
	a := b.alerter(db)
	defer a.close()
	a.put(ownerNote{tenant: 7, chat: "blocked", text: "one"})
	a.put(ownerNote{chat: "gone", text: "two"})
	eventuallyTrue(t, "both given up", func() bool { return alertsIn(t, db, "failed") == 2 })
	if missed, waiting := a.missed(context.Background(), Tenant{ID: 7, TelegramChatID: "blocked"}); missed != 1 || waiting != 0 {
		t.Errorf("the owner sees %d missed, %d waiting", missed, waiting)
	}
	if c := a.check(context.Background(), time.Now()); c.State != "warn" || !strings.Contains(c.Text, "2 not delivered") {
		t.Errorf("health: %+v", c)
	}

	b.set(func(string, string) (int, string) {
		return 429, `{"ok":false,"error_code":429,"parameters":{"retry_after":600}}`
	})
	a.put(ownerNote{chat: "3", text: "three"})
	eventuallyTrue(t, "told to wait", func() bool {
		var why, next string
		db.QueryRow(`SELECT last_error, next_at FROM alert_outbox WHERE chat = '3'`).Scan(&why, &next)
		return why == "asked to wait" && next > stamp(time.Now().Add(9*time.Minute))
	})
	b.mu.Lock()
	before := b.tries
	b.mu.Unlock()
	a.put(ownerNote{chat: "4", text: "four"})
	time.Sleep(200 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tries != before {
		t.Error("Telegram asked for a pause and was called again")
	}
}

// An alert too old to be of use isn't sent, and says so in System health.
func TestOldAlertsExpire(t *testing.T) {
	b, db := newAlertBot(t), alertDB(t)
	a := b.alerter(db)
	defer a.close()
	a.put(ownerNote{chat: "1", text: "yesterday's news", useful: -time.Minute})
	eventuallyTrue(t, "expired", func() bool { return alertsIn(t, db, "expired") == 1 })
	if l := b.list(); len(l) != 0 {
		t.Fatalf("sent: %v", l)
	}
}

// The owner hears once that the hotel is offline and once that it is back,
// though the VPS restarted during the outage, or was down when it began.
func TestOutageToldAcrossARestart(t *testing.T) {
	b, dir := newAlertBot(t), t.TempDir()
	// a slow machine must not make "just seen" look like "gone"
	start := func(lease, after time.Duration) *Server {
		s, err := New(Config{DataDir: dir, PublicURL: "http://x.example", Secret: strings.Repeat("s", 40), Lease: lease,
			OfflineAlertAfter: after, Telegram: &Telegram{Token: "test", BaseURL: b.URL, Client: b.Client()}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	ctx := context.Background()
	s := start(30*time.Millisecond, 700*time.Millisecond)
	if _, err := s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,created_at,telegram_chat_id) VALUES(7,'inn','Inn','edge',?1,'1'),(8,'old','Old','edge',?1,'2')`, stamp(time.Now())); err != nil {
		t.Fatal(err)
	}
	look := func() {
		t.Helper()
		told, err := s.outagesTold(ctx)
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.control.TenantsWithAlerts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if err := s.watchOutage(ctx, x, told); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Seen a moment before the VPS went down, and never since. The other
	// hotel has been away for a week: nothing new to tell.
	s.control.db.Exec(`UPDATE tenants SET last_seen_at = ? WHERE id = 7`, stamp(time.Now()))
	s.control.db.Exec(`UPDATE tenants SET last_seen_at = ? WHERE id = 8`, stamp(time.Now().AddDate(0, 0, -7)))
	s.Close()
	s = start(30*time.Millisecond, 700*time.Millisecond)
	look() // too soon after starting to say anything
	if l := b.list(); len(l) != 0 {
		t.Fatalf("told before the hotel had time to come back: %v", l)
	}
	time.Sleep(1100 * time.Millisecond) // last_seen_at is kept to the second
	look()
	look()
	if l := b.wait(t, "offline", 1); len(l) != 1 || !strings.Contains(l[0], "OFFLINE") {
		t.Fatalf("%v", l)
	}
	// Telegram having it isn't the same as our knowing that. Stopped in
	// between, the message is rightly sent again.
	eventuallyTrue(t, "noted as sent", func() bool { return alertsIn(t, s.control.db, "sent") == 1 })
	s.Close()
	s = start(time.Minute, 60*time.Millisecond)
	defer s.Close()
	time.Sleep(100 * time.Millisecond)
	look()
	s.hub.Touch(7)
	look()
	look()
	l := b.wait(t, "back online", 2)
	time.Sleep(100 * time.Millisecond)
	if l = b.list(); len(l) != 2 || !strings.Contains(l[1], "back ONLINE") {
		t.Fatalf("%v", l)
	}
}

// One hotel with hundreds of messages waiting doesn't delay another's
// booking confirmation, and invitations to review go last.
func TestGuestMessagesTakeTurns(t *testing.T) {
	c, err := openControl(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	c.db.Exec(`INSERT INTO tenants(id,slug,name,mode,created_at) VALUES(1,'busy','Busy','cloud','2026-01-01'),(2,'quiet','Quiet','cloud','2026-01-01')`)
	g := &guestSender{server: &Server{control: c, log: slog.New(slog.DiscardHandler)}}
	for i := range 300 {
		purpose := "confirmation"
		if i < 100 {
			purpose = "review"
		}
		g.put(context.Background(), c.db, guestJob{tenant: 1, purpose: purpose, dedupe: fmt.Sprint("a", i), Hotel: "Busy"})
	}
	g.put(context.Background(), c.db, guestJob{tenant: 2, purpose: "confirmation", dedupe: "b", Hotel: "Quiet"})
	if n, err := g.sendDue(context.Background()); n != 20 || err != nil {
		t.Fatalf("%d tried: %v", n, err)
	}
	var quiet, reviews int
	c.db.QueryRow(`SELECT count(CASE WHEN tenant_id = 2 THEN 1 END), count(CASE WHEN purpose = 'review' THEN 1 END) FROM guest_outbox WHERE attempts > 0`).Scan(&quiet, &reviews)
	if quiet != 1 || reviews != 0 {
		t.Errorf("in the first 20: %d of the quiet hotel's, %d invitations", quiet, reviews)
	}
}

// A hotel PC that stopped answering can't pile up questions on the VPS.
func TestHubKeepsFewQuestionsOpen(t *testing.T) {
	h := newHub(time.Minute)
	h.Touch(1)
	h.Touch(2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for range mostWaiting {
		wg.Add(1)
		go func() { defer wg.Done(); h.Call(ctx, 1, "hold", nil, nil, time.Minute) }()
	}
	eventuallyTrue(t, "all open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.links[1].waiting) == mostWaiting })
	if err := h.Call(ctx, 1, "hold", nil, nil, time.Minute); err != ErrOffline {
		t.Fatalf("one more: %v", err)
	}
	if err := h.Call(ctx, 2, "hold", nil, nil, time.Millisecond); err != ErrTimeout {
		t.Fatalf("another hotel: %v", err)
	}
	cancel()
	wg.Wait()
	h.mu.Lock()
	defer h.mu.Unlock()
	if n := len(h.links[1].waiting) + len(h.links[1].queue); n != 0 {
		t.Errorf("%d left behind", n)
	}
}
