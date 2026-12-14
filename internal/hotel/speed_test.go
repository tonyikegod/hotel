package hotel

import (
	"context"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The guest list used to work out every guest's last stay and sort them all.
// The faster way (T61) must give exactly the same guests in the same order:
// the latest stay first (ties: the newest guest first), then guests who never
// stayed, newest first.
func TestGuestListOrderUnchanged(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	var rooms []string
	for i := 0; i < 12; i++ {
		rooms = append(rooms, fmt.Sprint(101+i))
	}
	seed(t, h, rooms...)
	free, _ := h.FreeRooms(ctx, "2026-12-01", "2026-12-02")
	rnd := rand.New(rand.NewSource(7))
	var guests []int64
	day := func(d int) string {
		return time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, d).Format("2006-01-02")
	}
	for i := 0; i < 90; i++ {
		d := rnd.Intn(40) // many guests share a day, to test ties
		req := DeskBooking{RoomID: free[i%len(free)].ID, CheckIn: day(d * 3), CheckOut: day(d*3 + 1), Guest: Guest{Name: fmt.Sprintf("Guest %d", i), Phone: fmt.Sprintf("+23480%08d", i)}}
		if len(guests) > 10 && rnd.Intn(3) == 0 { // a returning guest
			req.GuestID = guests[rnd.Intn(len(guests))]
		}
		b, err := h.CreateDeskBooking(ctx, req)
		if err != nil {
			continue // the room was taken that night
		}
		if req.GuestID == 0 {
			guests = append(guests, b.GuestID)
		}
		if rnd.Intn(8) == 0 { // some guests only ever cancelled: they count as never stayed
			if _, err := h.Cancel(ctx, b.Ref, "test"); err != nil {
				t.Fatal(err)
			}
		}
	}
	old := func(q string, limit int) []int64 {
		where, args := "g.merged_into = 0", []any{}
		if q != "" {
			where += " AND g.name LIKE ?"
			args = append(args, "%"+q+"%")
		}
		rows, err := h.db.Query(guestSummarySelect+" WHERE "+where+" ORDER BY last_stay DESC, g.id DESC LIMIT ?", append(args, limit)...)
		if err != nil {
			t.Fatal(err)
		}
		list, _ := scanGuestSummaries(rows)
		var ids []int64
		for _, g := range list {
			ids = append(ids, g.ID)
		}
		return ids
	}
	for _, limit := range []int{1, 5, 17, 50, 200} {
		for _, q := range []string{"", "Guest 1"} {
			list, err := h.SearchGuests(ctx, q, limit)
			if err != nil {
				t.Fatal(err)
			}
			var got []int64
			for _, g := range list {
				got = append(got, g.ID)
			}
			if want := old(q, limit); !reflect.DeepEqual(got, want) {
				t.Fatalf("q=%q limit %d:\n got  %v\n want %v", q, limit, got, want)
			}
		}
	}
	// the totals are the same as before too
	list, _ := h.SearchGuests(ctx, "", 200)
	rows, _ := h.db.Query(guestSummarySelect + " WHERE g.merged_into = 0 ORDER BY last_stay DESC, g.id DESC LIMIT 200")
	want, _ := scanGuestSummaries(rows)
	if !reflect.DeepEqual(list, want) {
		t.Fatal("guest summaries differ from the old query")
	}
}

// The bookings search finds the same bookings by code, name or phone.
func TestBookingSearchUnchanged(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	free, _ := h.FreeRooms(ctx, "2026-12-12", "2026-12-13")
	var refs []string
	for i, g := range []Guest{{Name: "Ada Obi", Phone: "+2348031112233"}, {Name: "Tunde Ade", Phone: "+2348099990000"}, {Name: "Adamu Bello", Phone: "+2347011112222"}} {
		b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: free[i].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: g})
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, b.Ref)
	}
	for q, want := range map[string][]string{
		"ada":         {refs[0], refs[2]}, // name, any case
		"Ade":         {refs[1]},
		"0999":        {refs[1]}, // phone
		refs[2][3:7]:  {refs[2]}, // part of a booking code
		"nobody here": nil,
	} {
		got, err := h.SearchBookings(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var g []string
		for _, b := range got {
			g = append(g, b.Ref)
		}
		if strings.Join(g, ",") != strings.Join(want, ",") {
			t.Fatalf("search %q: got %v, want %v", q, g, want)
		}
	}
}

// The new index is used for a guest's stays.
func TestGuestStayIndexIsUsed(t *testing.T) {
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	plan := queryPlan(t, h.db, `SELECT COALESCE(MAX(b.check_in), '') FROM bookings b WHERE b.guest_id = ? AND b.status IN `+stayStatuses, 1)
	if !strings.Contains(plan, "bookings_guest_stay") {
		t.Fatalf("plan:\n%s", plan)
	}
	plan = queryPlan(t, h.db, `SELECT id FROM bookings WHERE ref LIKE ?`, "%A%")
	if !strings.Contains(plan, "COVERING INDEX") {
		t.Fatalf("the booking-code search reads whole bookings:\n%s", plan)
	}
}

// Reports read a month of orders through the closing-time index, not every
// paid order the hotel ever had.
func TestReportOrdersUseTheDateIndex(t *testing.T) {
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	plan := queryPlan(t, h.db, salesByOutletSQL, "2026-12-01T00:00:00Z", "2027-01-01T00:00:00Z")
	if !strings.Contains(plan, "orders_closed") || strings.Contains(plan, "orders_status") {
		t.Fatalf("plan:\n%s", plan)
	}
	plan = queryPlan(t, h.db, `SELECT check_in FROM bookings WHERE check_in < ? AND check_out > ?`, "2027-01-01", "2026-12-01")
	if !strings.Contains(plan, "bookings_check_out") {
		t.Fatalf("stays overlapping a month read from the start of time:\n%s", plan)
	}
}

// Today's arrivals, departures and counts read only bookings in that state.
func TestTodayUsesTheStatusIndex(t *testing.T) {
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	for _, q := range []string{
		bookingSelect + ` WHERE b.status = 'confirmed' AND b.check_in <= ? ORDER BY r.number LIMIT 500`,
		bookingSelect + ` WHERE b.status = 'checked_in' AND b.check_out <= ? ORDER BY r.number LIMIT 500`,
	} {
		if plan := queryPlan(t, h.db, q, "2026-12-12"); !strings.Contains(plan, "bookings_status") {
			t.Fatalf("plan:\n%s", plan)
		}
	}
	if plan := queryPlan(t, h.db, `SELECT COUNT(*) FROM bookings WHERE status = 'checked_in'`); !strings.Contains(plan, "bookings_status") {
		t.Fatalf("plan:\n%s", plan)
	}
}
