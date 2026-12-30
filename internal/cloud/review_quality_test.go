package cloud

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"hms/internal/hotel"
)

func TestReviewSpread(t *testing.T) {
	s, h, other := mediaServer(t)
	ctx := context.Background()
	n := 0
	add := func(tid int64, rating, clean, staff, removed int) {
		t.Helper()
		n++
		if _, err := s.control.db.Exec(`INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,clean,staff,submitted_at,removed,stayed) VALUES(?,?,?,?,?,?,?,?,'2026-11')`,
			tid, fmt.Sprint("R", n), "2026-12-01T10:00:00Z", rating, clean, staff, fmt.Sprintf("2026-12-02T10:%02d:00Z", n), removed); err != nil {
			t.Fatal(err)
		}
	}
	add(h.ID, 5, 4, 0, 0)
	add(h.ID, 4, 5, 5, 0)
	if sp, err := s.reviewSpread(ctx, h.ID); err != nil || sp.Many != 2 || sp.Avg != "" || sp.Stars != nil {
		t.Fatalf("two reviews are too few for an average: %+v %v", sp, err)
	}
	add(h.ID, 4, 4, 0, 0)
	add(h.ID, 4, 0, 5, 0) // cleanliness not rated: not a zero
	add(h.ID, 1, 1, 1, 1) // removed
	add(other.ID, 1, 1, 1, 0)
	sp, err := s.reviewSpread(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 17 of 4 is 4.25, shown as 4.3; staff has only two ratings, so none.
	if got := fmt.Sprintf("%+v", sp); got != "{Many:4 Avg:4.3 Stars:[{Stars:5 Many:1} {Stars:4 Many:3} {Stars:3 Many:0} {Stars:2 Many:0} {Stars:1 Many:0}] Parts:[{Name:Cleanliness Avg:4.3 Tens:43 Many:3}]}" {
		t.Fatal(got)
	}
	if line := s.ratingLine(ctx, h.ID); line != "4.3 · 4 reviews" {
		t.Fatal("the banner and the reviews disagree:", line)
	}
	list, err := s.someReviews(ctx, h.ID, 4, 2, 0)
	if err != nil || len(list) != 2 || list[0].Parts != "Staff 5" || list[0].Stayed != "November 2026" {
		t.Fatalf("%+v %v", list, err)
	}
}

// Many reports of one review are one thing to decide, and none hides it.
func TestReviewReportsCountUp(t *testing.T) {
	s, h, _ := mediaServer(t)
	ctx := context.Background()
	if _, err := s.control.db.Exec(`INSERT INTO stay_reviews(id,tenant_id,booking_ref,created_at,rating,comment,submitted_at) VALUES(7,?,'R','x',1,'Bad','y')`, h.ID); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"bad for us", "x"}, {"", "x"}, {"other", " "}} {
		if s.fileReport(ctx, 7, x[0], x[1], false) == nil {
			t.Errorf("%q was taken", x)
		}
	}
	if s.fileReport(ctx, 7, "fake", "", true) == nil {
		t.Error("a hotel must say why")
	}
	for range 5 {
		if err := s.fileReport(ctx, 7, "abuse", "", false); err != nil {
			t.Fatal(err)
		}
	}
	var rows, times int
	s.control.db.QueryRow(`SELECT count(*),sum(times) FROM review_reports`).Scan(&rows, &times)
	if v, err := s.oneReview(ctx, h.ID, 7); rows != 1 || times != 5 || err != nil || !v.Reported {
		t.Fatal(rows, times, v, err)
	}
	if _, err := s.oneReview(ctx, h.ID+1, 7); err == nil {
		t.Error("another hotel's review")
	}
}

// When the message can't be queued there is no invitation either, so the
// guest is still asked the next time round.
func TestReviewInvitationAndMessageAreOneStep(t *testing.T) {
	s, _ := guideServer(t)
	s.cfg.Mail = &Mailer{Host: "127.0.0.1", Port: "1", From: "x@example.org"} // refuses at once
	ctx := context.Background()
	h, err := s.control.CreateTenant(ctx, SignupInput{Name: "Palm View", Slug: "palmview", Phone: "+2348011111111", City: "Lagos", Email: "p@example.com", Password: "owner-password", Mode: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	s.control.db.Exec(`INSERT OR IGNORE INTO listings(tenant_id) VALUES(?)`, h.ID)
	s.control.db.Exec(`CREATE TRIGGER no_mail BEFORE INSERT ON guest_outbox BEGIN SELECT raise(ABORT,'disk full'); END`)
	db, err := s.hotelDB(h)
	if err != nil {
		t.Fatal(err)
	}
	rt, _ := db.SaveRoomType(ctx, hotel.RoomType{Name: "Room", RateKobo: 1000000})
	room, err := db.SaveRoom(ctx, hotel.Room{Number: "1", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	today := lagosDate(s.now())
	b, err := db.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: room.ID, CheckIn: today, CheckOut: s.now().AddDate(0, 0, 2).Format("2006-01-02"), Guest: hotel.Guest{Name: "Ada", Phone: "08031234567", Email: "ada@example.org"}, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	ref := b.Ref
	if _, err := db.CheckOut(ctx, ref, true); err != nil {
		t.Fatal(err)
	}
	h.NotifyGuests = true
	count := func() (n int) {
		s.control.db.QueryRow(`SELECT count(*) FROM stay_reviews WHERE booking_ref=?`, ref).Scan(&n)
		return
	}
	s.inviteReview(ctx, h, db, ref)
	if count() != 0 {
		t.Fatal("an invitation nobody will ever get")
	}
	s.control.db.Exec(`DROP TRIGGER no_mail`)
	s.inviteReview(ctx, h, db, ref)
	s.inviteReview(ctx, h, db, ref)
	var body, month string
	var n int
	s.control.db.QueryRow(`SELECT count(*),max(payload) FROM guest_outbox WHERE purpose='review'`).Scan(&n, &body)
	s.control.db.QueryRow(`SELECT stayed FROM stay_reviews WHERE booking_ref=?`, ref).Scan(&month)
	if count() != 1 || n != 1 || !strings.Contains(body, "/review/") || len(month) != 7 {
		t.Fatal(count(), n, body, month)
	}
}

// 100,000 reviews: a hotel's page reads only that hotel's.
func TestReviewsStayQuick(t *testing.T) {
	s, h, _ := mediaServer(t)
	if _, err := s.control.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<100000)
		INSERT INTO stay_reviews(tenant_id,booking_ref,created_at,rating,comment,submitted_at) SELECT 1+i%2,'R'||i,'x',1+i%5,'Fine',printf('2026-12-01T%06d',i) FROM n`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	start := time.Now()
	list, err := s.someReviews(ctx, h.ID, 0, 11, 0)
	page := time.Since(start)
	start = time.Now()
	sp, err2 := s.reviewSpread(ctx, h.ID)
	t.Logf("one hotel with 50,000 of 100,000 reviews: a page in %s, the figures in %s", page, time.Since(start))
	if err != nil || err2 != nil || len(list) != 11 || sp.Many != 50000 {
		t.Fatal(err, err2, len(list), sp.Many)
	}
	var how string
	var a, b, c int
	if s.control.db.QueryRow(`EXPLAIN QUERY PLAN `+reviewCols+`v.tenant_id=? ORDER BY v.submitted_at DESC,v.id DESC LIMIT 11`, h.ID).Scan(&a, &b, &c, &how); !strings.Contains(how, "INDEX") && !strings.Contains(how, "PRIMARY KEY") {
		t.Fatal(how)
	}
}

// Topics come from whole words: "generous" isn't the generator, and a review
// that says nothing is about nothing.
func TestReviewTopics(t *testing.T) {
	list := []stayReview{{Comment: "No light until 9pm, the GEN was off."}, {Comment: "Generous portions at breakfast"}, {Comment: "Wi-Fi good; hot water, always."}, {Comment: ""}}
	if got := fmt.Sprint(countTopics(list)); got != "[{power Light and generator 1} {water Water 1} {food Food and breakfast 1} {wifi Wi-Fi 1}]" {
		t.Fatal(got)
	}
	for _, x := range []struct {
		topic, word string
		want        bool
	}{{"", "", true}, {"", "wat", true}, {"", "HOT water", true}, {"", "cold water", false}, {"water", "always", true}, {"power", "water", false}, {"nothing", "", false}, {"", "%", true}} {
		if mentions(list[2].Comment, x.topic, x.word) != x.want {
			t.Errorf("%+v", x)
		}
	}
}
