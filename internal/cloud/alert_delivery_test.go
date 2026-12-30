package cloud

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A slow Telegram request for one hotel must not block deliveries to all
// other hotels. For one recipient, outage and restoration must stay ordered.
func TestOwnerAlertDeliveryIsolation(t *testing.T) {
	const slowChat, fastChat = "5550001", "5550002"
	if alertShard(slowChat) == alertShard(fastChat) {
		t.Fatal("test chats must use separate workers")
	}
	type message struct {
		Chat string `json:"chat_id"`
		Text string `json:"text"`
	}
	received := make(chan message, 8)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			http.Error(w, "bad message", http.StatusBadRequest)
			return
		}
		received <- m
		if m.Text == "outage" {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	defer close(release)
	a := newAlerter(func() botSettings { return botSettings{} }, func(string, ...any) {})
	defer a.stop()
	tg := &Telegram{Token: "test", BaseURL: srv.URL, Client: srv.Client()}
	next := func(want string) {
		t.Helper()
		select {
		case m := <-received:
			if m.Text != want {
				t.Fatalf("got %q, want %q", m.Text, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
	a.enqueue(tg, slowChat, "outage", false)
	next("outage")
	a.enqueue(tg, slowChat, "restored", false)
	a.enqueue(tg, fastChat, "other hotel", false)
	next("other hotel")

	// Unblock the first request without closing release twice.
	// Sending is sufficient because only the first request is blocked.
	select {
	case release <- struct{}{}:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked request disappeared")
	}
	next("restored")
}

func TestOwnerAlertQueueBudget(t *testing.T) {
	a := newAlerter(func() botSettings { return botSettings{} }, func(string, ...any) {})
	defer a.stop()
	total := 0
	for _, q := range a.q {
		total += cap(q)
	}
	if total != alertQueueSize || len(a.q) != alertWorkers {
		t.Fatalf("unexpected worker or queue budget: %d workers, %d slots", len(a.q), total)
	}
}
