package cloud

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hms/internal/link"
)

func TestAlertPressureCannotAcknowledgeAnUnqueuedEvent(t *testing.T) {
	db, b := alertDB(t), newAlertBot(t)
	a := b.alerter(db)
	a.close()
	q := newStopped(db, a)
	for i := range alertsWait {
		if err := q.put(ownerNote{chat: "flood", tenant: 1, dedupe: fmt.Sprint(i), text: "private"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.put(ownerNote{chat: "flood", tenant: 1, dedupe: "0", text: "private"}); err != nil {
		t.Fatal("duplicate must remain idempotent", err)
	}
	next := ownerNote{chat: "flood", tenant: 1, dedupe: "new", text: "private"}
	if err := q.put(next); !errors.Is(err, errAlertFull) {
		t.Error("full chat acknowledged an alert that never reached disk")
	}
	if err := q.put(ownerNote{chat: "quiet", tenant: 2, dedupe: "other", text: "quiet"}); err != nil {
		t.Fatal(err)
	}
	c := q.check(t.Context(), time.Now())
	if c.State != "warn" || strings.Contains(c.Text, "flood") || strings.Contains(c.Text, "private") {
		t.Error(c)
	}
	if _, err := db.Exec("UPDATE alert_outbox SET status='sent',text='' WHERE dedupe='0'"); err != nil {
		t.Fatal(err)
	}
	if err := q.put(next); err != nil {
		t.Fatal(err)
	}
	if alertsIn(t, db, "waiting") != alertsWait+1 {
		t.Fatal("retry lost")
	}
}

func TestAlertDispatchLease(t *testing.T) {
	db, b := alertDB(t), newAlertBot(t)
	a := b.alerter(db)
	a.close()
	q := newStopped(db, a)
	for _, id := range []string{"one", "two"} {
		if err := q.put(ownerNote{chat: "chat", dedupe: id, text: id}); err != nil {
			t.Fatal(err)
		}
	}
	take := func(n int) []dueAlert {
		d, err := q.due(t.Context(), nil)
		if err != nil || len(d) != n {
			t.Fatalf("got %d eligible, want %d: %v", len(d), n, err)
		}
		return d
	}
	first := take(1)[0]
	take(0)
	// Simulate a process dying after handoff and a late refusal.
	if _, err := db.Exec("UPDATE alert_outbox SET next_at=? WHERE id=?", stamp(time.Now().Add(-time.Second)), first.id); err != nil {
		t.Fatal(err)
	}
	again := take(1)[0]
	if again.id != first.id {
		t.Fatal("overtaken")
	}
	q.finish(alertResult{again, nil})
	q.finish(alertResult{first, &telegramError{code: 403}})
	if alertsIn(t, db, "sent") != 1 || take(1)[0].text != "two" {
		t.Fatal("late response changed a newer outcome")
	}
}

func TestCancelledPollCannotConsumeWork(t *testing.T) {
	h := newHub(time.Minute)
	h.Touch(3)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h.mu.Lock()
	l := h.links[3]
	l.queue = []link.Request{{ID: "still waiting"}}
	h.mu.Unlock()
	if got := h.Poll(ctx, 3, time.Millisecond); len(got) > 0 {
		t.Fatal("cancelled poll took a request")
	}
	if got := h.Poll(t.Context(), 3, time.Millisecond); len(got) != 1 {
		t.Fatal("live poll lost request")
	}
	if err := h.Call(ctx, 3, "hold", make(chan int), nil, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAlertBurst512(t *testing.T) {
	db, b := alertDB(t), newAlertBot(t)
	a := b.alerter(db)
	a.close()
	q := newStopped(db, a)
	const total = 512
	const chats = 32
	for i := range total {
		if err := q.put(ownerNote{chat: strconv.Itoa(i % chats), tenant: int64(1 + i%chats), dedupe: strconv.Itoa(i), text: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var elapsed []time.Duration
	start := time.Now()
	b.set(func(chat, text string) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		elapsed = append(elapsed, time.Since(start))
		return 0, ""
	})
	worker := b.alerter(db)
	defer worker.close()
	for time.Since(start) < 90*time.Second && alertsIn(t, db, "sent") != total {
		time.Sleep(30 * time.Millisecond)
	}
	got := b.list()
	if len(got) != total || alertsIn(t, db, "sent") != total {
		t.Fatal("accepted", len(got))
	}
	counts := [chats]int{}
	for _, line := range got {
		var chat, id int
		if _, err := fmt.Sscan(line, &chat, &id); err != nil || chat < 0 || chat >= chats || id != chat+chats*counts[chat] {
			t.Fatal("unexpected order", line)
		}
		counts[chat]++
	}
	var kept int
	if err := db.QueryRow("SELECT count(*) FROM alert_outbox WHERE text!='' OR attempts!=1").Scan(&kept); err != nil || kept != 0 {
		t.Fatal(kept, err)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Logf("worker start to fake HTTP receipt n=%d p50=%v p95=%v p99=%v", len(elapsed), elapsed[255], elapsed[486], elapsed[506])
}

func TestAlertPauseAcrossRestart(t *testing.T) {
	db, b := alertDB(t), newAlertBot(t)
	a := b.alerter(db)
	a.close()
	q := newStopped(db, a)
	for _, id := range []string{"paused", "new", "expired"} {
		if err := q.put(ownerNote{chat: id, dedupe: id, text: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("UPDATE alert_outbox SET last_error='asked to wait',next_at=? WHERE chat='paused'", stamp(time.Now().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE alert_outbox SET expires_at='2000-01-01T00:00:00Z' WHERE chat='expired'"); err != nil {
		t.Fatal(err)
	}
	worker := b.alerter(db)
	defer worker.close()
	eventuallyTrue(t, "expired during provider pause", func() bool { return alertsIn(t, db, "expired") == 1 })
	var n int
	if err := db.QueryRow("SELECT count(*) FROM alert_outbox WHERE attempts>0 OR (status='expired' AND text!='')").Scan(&n); err != nil || n != 0 || len(b.list()) != 0 {
		t.Fatal(n, err)
	}
}

func TestMalformedSuccessIsUnknown(t *testing.T) {
	b := newAlertBot(t)
	b.set(func(string, string) (int, string) { return 200, `{"ok":true}truncated` })
	bot := Telegram{Token: "test", BaseURL: b.URL, Client: b.Client()}
	var te *telegramError
	if err := bot.Send(t.Context(), "chat", "message"); !errors.As(err, &te) || te.code != 0 {
		t.Fatal(err)
	}
}
