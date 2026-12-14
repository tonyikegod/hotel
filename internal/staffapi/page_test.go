package staffapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

func init() { auth.Iterations = 1000 }

type pageAPI struct {
	t *testing.T
	a *API
}

func newPageAPI(t *testing.T) (*pageAPI, *hotel.Hotel) {
	t.Helper()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	sig, _ := auth.NewSigner("paging-test-secret-paging-test-secret-01")
	return &pageAPI{t, New(Options{Hotel: h, Signer: sig})}, h
}

func (p *pageAPI) login(user, pw string) string {
	r := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader([]byte(fmt.Sprintf(`{"username":%q,"password":%q}`, user, pw))))
	w := httptest.NewRecorder()
	p.a.ServeHTTP(w, r)
	var out struct{ Token string }
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Token == "" {
		p.t.Fatalf("login %s: %d %s", user, w.Code, w.Body)
	}
	return out.Token
}

// get returns the status, the answer and the X-Next-Offset header.
func (p *pageAPI) get(tok, path string, out any) (int, string) {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	p.a.ServeHTTP(w, r)
	if out != nil && w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			p.t.Fatalf("%s: %v", path, err)
		}
	}
	return w.Code, w.Header().Get("X-Next-Offset")
}

// pages walks a list page by page and returns every row's id, in order.
func pages[T any](t *testing.T, p *pageAPI, tok, path string, size int, id func(T) string) []string {
	t.Helper()
	var got []string
	offset, n := 0, 0
	for {
		var list []T
		code, next := p.get(tok, fmt.Sprintf("%s&limit=%d&offset=%d", path, size, offset), &list)
		if code != 200 {
			t.Fatalf("%s page %d: %d", path, n, code)
		}
		if len(list) > size {
			t.Fatalf("%s: page of %d rows, asked for %d", path, len(list), size)
		}
		for _, r := range list {
			got = append(got, id(r))
		}
		n++
		if next == "" {
			if len(list) == 0 && offset > 0 {
				t.Fatalf("%s: an empty last page", path)
			}
			return got
		}
		if len(list) != size {
			t.Fatalf("%s: a short page (%d) that says more follows", path, len(list))
		}
		o, _ := strconv.Atoi(next)
		if o != offset+size {
			t.Fatalf("%s: next offset %d after %d+%d", path, o, offset, size)
		}
		offset = o
	}
}

// Every paged list gives, page by page, exactly the rows it gives in one
// go, in the same order, with no row twice and none missing.
func TestPagingOnTheServer(t *testing.T) {
	p, h := newPageAPI(t)
	ctx := context.Background()
	if _, err := h.CreateStaff(ctx, "boss", "boss-password-1", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateStaff(ctx, "cleaner", "cleaner-password-1", "housekeeping"); err != nil {
		t.Fatal(err)
	}
	rt, _ := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 2500000})
	var rooms []int64
	for i := 0; i < 4; i++ {
		r, _ := h.SaveRoom(ctx, hotel.Room{Number: fmt.Sprint(101 + i), RoomTypeID: rt.ID, Active: true})
		rooms = append(rooms, r.ID)
	}
	// 13 bookings for 13 guests called Ada, spread over rooms and nights
	today := h.Today()
	for i := 0; i < 13; i++ {
		day := mustDay(t, today, -30+2*(i/4))
		out := mustDay(t, day, 1)
		if _, err := h.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: rooms[i%4], CheckIn: day, CheckOut: out,
			Guest: hotel.Guest{Name: fmt.Sprintf("Ada %02d", i), Phone: fmt.Sprintf("+2348030000%03d", i)}}); err != nil {
			t.Fatal(err)
		}
		h.Audit(ctx, hotel.Actor{Name: "boss"}, "test", fmt.Sprint(i), "")
	}
	boss := p.login("boss", "boss-password-1")
	from := mustDay(t, today, -40)

	type booking struct{ Ref string }
	type guest struct{ ID int64 }
	type audit struct{ ID int64 }
	ref := func(b booking) string { return b.Ref }
	for _, c := range []struct {
		name, path string
		walk       func(size int) []string
		all        func() []string
	}{
		{"bookings", "/api/v1/bookings?from=" + from + "&to=" + today,
			func(n int) []string {
				return pages(t, p, boss, "/api/v1/bookings?from="+from+"&to="+today, n, ref)
			}, nil},
		{"search", "/api/v1/bookings/search?q=Ada",
			func(n int) []string { return pages(t, p, boss, "/api/v1/bookings/search?q=Ada", n, ref) }, nil},
		{"guests", "/api/v1/guests?q=",
			func(n int) []string {
				return pages(t, p, boss, "/api/v1/guests?q=", n, func(g guest) string { return fmt.Sprint(g.ID) })
			}, nil},
		{"audit", "/api/v1/audit?x=1",
			func(n int) []string {
				return pages(t, p, boss, "/api/v1/audit?x=1", n, func(a audit) string { return fmt.Sprint(a.ID) })
			}, nil},
	} {
		// all at once, as before paging
		var whole []json.RawMessage
		if code, next := p.get(boss, c.path, &whole); code != 200 || next != "" {
			t.Fatalf("%s without paging: %d, next %q", c.name, code, next)
		}
		if len(whole) < 13 {
			t.Fatalf("%s: only %d rows", c.name, len(whole))
		}
		want := c.walk(1000)
		if len(want) != len(whole) {
			t.Fatalf("%s: one big page has %d rows, no paging %d", c.name, len(want), len(whole))
		}
		for _, size := range []int{1, 4, 5, len(want) - 1, len(want)} {
			got := c.walk(size)
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("%s in pages of %d:\n got  %v\n want %v", c.name, size, got, want)
			}
		}
		// past the end: an empty page, no next
		var list []json.RawMessage
		if code, next := p.get(boss, fmt.Sprintf("%s&limit=5&offset=%d", c.path, len(want)+10), &list); code != 200 || next != "" || len(list) != 0 {
			t.Fatalf("%s past the end: %d %q %d rows", c.name, code, next, len(list))
		}
	}

	// Paging doesn't change who may see a list (rule 11).
	cleaner := p.login("cleaner", "cleaner-password-1")
	for _, path := range []string{"/api/v1/bookings/search?q=Ada&limit=2", "/api/v1/guests?q=&limit=2", "/api/v1/audit?limit=2",
		"/api/v1/bookings?from=" + from + "&to=" + today + "&limit=2"} {
		if code, _ := p.get(cleaner, path, nil); code != 403 {
			t.Fatalf("housekeeping got %d for %s", code, path)
		}
	}
	// A page can't be bigger than the cap.
	var list []json.RawMessage
	p.get(boss, "/api/v1/audit?limit=100000", &list)
	if len(list) > hotel.MaxPage-1 {
		t.Fatalf("page of %d rows", len(list))
	}
}

func mustDay(t *testing.T, day string, add int) string {
	t.Helper()
	d, err := timeParse(day)
	if err != nil {
		t.Fatal(err)
	}
	return d.AddDate(0, 0, add).Format("2006-01-02")
}

func timeParse(day string) (time.Time, error) { return time.Parse("2006-01-02", day) }
