package e2e

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/cloud"
	"hms/internal/link"
)

// heldBack is a hotel's line on which its changes don't get through, though
// everything else does: as in the minutes after hours without internet, or
// when sending is stopped after a restore.
type heldBack struct {
	next http.RoundTripper
	on   *atomic.Bool
}

func (h heldBack) RoundTrip(r *http.Request) (*http.Response, error) {
	if h.on.Load() && r.URL.Path == link.PathChanges {
		return nil, errors.New("held back by the test")
	}
	return h.next.RoundTrip(r)
}

// TestSearchNeverSaysFreeFromAnOldCopy (T187): a hotel's PC is online and has
// sold its last room at the desk, but the website hasn't heard yet. Search
// must not say the room is free. Before T187 it did.
func TestSearchNeverSaysFreeFromAnOldCopy(t *testing.T) {
	ts, _ := startCloudWith(t, t.TempDir(), func(*cloud.Config) {})
	code := signup(t, ts.URL, "grandview", "edge")
	var hold atomic.Bool
	pc := startEdgeWith(t, t.TempDir(), ts.URL, code, &http.Client{Timeout: 5 * time.Second, Transport: heldBack{http.DefaultTransport, &hold}})
	desk := staffLogin(t, pc.http.URL, "admin", "admin-password")
	rt := desk.must("POST", "/api/v1/room-types", map[string]any{"name": "Deluxe", "rate_kobo": 4500000, "capacity": 2, "sell_online": true})
	room := desk.must("POST", "/api/v1/rooms", map[string]any{"number": "201", "room_type_id": rt["id"], "active": true})
	owner := ownerLogin(t, ts.URL, "grandview")
	uploadPhoto(t, owner, "kind=cover", phonePhoto(100, 100, false))
	in, out := stayIn(6)
	find := ts.URL + "/find?check_in=" + in + "&check_out=" + out
	free := func() bool { return strings.Contains(getPage(t, find), "Available on your dates") }
	eventually(t, "the room shows as free", free)

	hold.Store(true)
	desk.must("POST", "/api/v1/bookings", map[string]any{"room_id": room["id"], "check_in": in, "check_out": out, "guest": map[string]string{"name": "Walk In", "phone": "08030000000"}})
	eventually(t, "nothing is promised", func() bool { return !free() })
	for range 10 { // and it stays so, for as long as the copy is old
		time.Sleep(100 * time.Millisecond)
		if free() {
			t.Fatal("a sold room shows as free")
		}
	}
	if p := getPage(t, find); !strings.Contains(p, "grandview") {
		t.Error("the hotel itself should stay in the list")
	}
	hold.Store(false)
	eventually(t, "sold out, once the website knows", func() bool { return strings.Contains(getPage(t, find), "Sold out on your dates") })
}
