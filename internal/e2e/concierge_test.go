package e2e

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestContactConcierge(t *testing.T) {
	ts, _ := startCloud(t)
	ask := func(v url.Values) string {
		t.Helper()
		r, err := http.PostForm(ts.URL+"/contact/concierge", v)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 {
			t.Fatalf("assistant: %d %s", r.StatusCode, b)
		}
		return string(b)
	}
	if p := getPage(t, ts.URL+"/contact"); !strings.Contains(p, "Ask GHMS") || !strings.Contains(p, "Send message to GHMS team") {
		t.Fatal("contact must offer concierge and a human support route")
	}
	if p := ask(url.Values{"question": {"Hello"}}); !strings.Contains(p, "Are you looking for a hotel or hotel service") {
		t.Fatal("ambiguous question must ask about intent")
	}
	if p := ask(url.Values{"question": {"How much is a room with a swimming pool?"}}); !strings.Contains(p, "Choose state") || !strings.Contains(p, "Town or area") {
		t.Fatal("guest must be asked for location")
	}
	if p := ask(url.Values{"question": {"I own a hotel with rooms"}}); !strings.Contains(p, "Explore hotel software") {
		t.Fatal("owner was not guided to hotel onboarding")
	}
	if p := ask(url.Values{"question": {"My booking payment failed"}}); !strings.Contains(p, "Contact the team") {
		t.Fatal("existing payment issues should be routed to support")
	}
	if p := ask(url.Values{"question": {"book hotel"}, "state": {"Delta"}, "location": {"Warri"}}); !strings.Contains(p, "Hotels in Warri, Delta") || !strings.Contains(p, "Open full hotel search") {
		t.Fatal("guest must receive local search link even without matches")
	}
}
