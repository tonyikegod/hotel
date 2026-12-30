package cloud

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"hms/internal/hotel"
)

// What guests say most: only from enough recent reviews, both sides shown,
// and every word one a guest wrote.
func TestWhatGuestsSay(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	at := func(months int) string { return stamp(now.AddDate(0, -months, 0)) }
	list := []stayReview{
		{Rating: 5, Sent: at(0), Comment: "Lovely stay. Light all night, no noise! Come again"},
		{Rating: 1, Sent: at(1), Comment: "No light until 9pm. Staff were kind"},
		{Rating: 3, Sent: at(2), Comment: "The generator is old"},
		{Rating: 2, Sent: at(3), Comment: "NEPA all day\nbad"},
		{Rating: 4, Sent: at(4), Comment: "Good pool"},
	}
	got := fmt.Sprintf("%+v", whatGuestsSay(list, now))
	if got != "[{Key:power Name:Light and generator Many:4 High:1 Low:2 Good:Light all night, no noise Bad:No light until 9pm}]" {
		t.Fatal(got)
	}
	if x := whatGuestsSay(list[:2], now); len(x) != 0 {
		t.Error("two reviews are not what guests say:", x)
	}
	for i := range list {
		list[i].Sent = at(13)
	}
	if x := whatGuestsSay(list, now); len(x) != 0 {
		t.Error("from more than a year ago:", x)
	}
	long := whatGuestsSay([]stayReview{{Rating: 5, Sent: at(0), Comment: strings.Repeat("water ", 160)}, {Rating: 5, Sent: at(0), Comment: "water"}, {Rating: 5, Sent: at(0), Comment: "water"}}, now)
	if n := len([]rune(long[0].Good)); n > sayWords+1 {
		t.Error("a sentence of", n)
	}
}

// A hotel back after days without internet still asks its guests, up to the
// last second of the seventh day.
func TestInvitationWindow(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	for _, x := range []struct {
		kind, at string
		want     bool
	}{
		{hotel.EventCheckOut, stamp(now), true},
		{hotel.EventCheckOut, stamp(now.Add(-inviteWithin + time.Second)), true},
		{hotel.EventCheckOut, stamp(now.Add(-inviteWithin)), false},
		{hotel.EventCheckOut, stamp(now.Add(time.Hour)), true}, // a hotel PC with a fast clock
		{hotel.EventCheckOut, "yesterday", false},
		{hotel.EventPayment, stamp(now), false},
	} {
		if got := invitesReview(hotel.Event{Kind: x.kind, CreatedAt: x.at}, now); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}

// The page of a hotel with 50,000 reviews, the words of the newest 1,000 read.
func TestReviewPageWithManyReviews(t *testing.T) {
	s := landingServer(t, 1)
	for i := 1; i < 3; i++ {
		if _, err := s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,created_at) VALUES(?,?,'Inn','cloud','')`, i, fmt.Sprint("inn", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.control.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<100000)
		INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,comment,submitted_at) SELECT 1+i%2,'R'||i,'x',1+i%5,'The light went twice and the water was hot. Staff polite, breakfast fine.',strftime('%Y-%m-%dT%H:%M:%SZ','now','-'||(i%400)||' days') FROM n`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	w := get(s, "/h/inn1/reviews")
	took := time.Since(start)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "What guests mention most") || w.Body.Len() > 50<<10 {
		t.Fatal(w.Code, w.Body.Len())
	}
	t.Logf("%s, %d bytes before compression", took, w.Body.Len())
	// No clock here: with the race checker on a busy machine it says nothing
	// about the server. What keeps the page quick is what the database reads.
	plan := func(q string, args ...any) string {
		rows, err := s.control.db.Query("EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var all []string
		for rows.Next() {
			var a, b, c int
			var how string
			rows.Scan(&a, &b, &c, &how)
			all = append(all, how)
		}
		return strings.Join(all, "; ")
	}
	if how := plan(`SELECT count(*),coalesce(sum(rating),0),coalesce(sum(clean),0),coalesce(sum(value),0) FROM stay_reviews WHERE tenant_id=? AND rating IS NOT NULL AND removed=0`, 1); !strings.Contains(how, "COVERING INDEX stay_reviews_figures") {
		t.Error("the figures read the reviews themselves:", how)
	}
	if how := plan(reviewCols+`v.tenant_id=? ORDER BY v.submitted_at DESC,v.id DESC LIMIT 11`, 1); strings.Contains(how, "TEMP B-TREE") {
		t.Error("a page sorts every review:", how)
	}
}
