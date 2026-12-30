package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A guest is never given back more than they paid: not in parts, not by two
// desks at once, not by taking the payment away afterwards.
func TestRefundsStayWithinPayments(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-03", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}
	by := Actor{ID: 1, Name: "Ngozi"}
	post := func(kind string, naira int64, request string) (Folio, error) {
		return h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: kind, Method: "cash", AmountKobo: naira * 100, RequestID: request}, by)
	}
	refused := func(err error, code, words string) {
		t.Helper()
		if CodeOf(err) != code || !strings.Contains(err.Error(), words) {
			t.Errorf("want %s with %q, got %v", code, words, err)
		}
	}
	_, err = post("refund", 1, "")
	refused(err, "too_much", "nothing is left")
	f, err := post("payment", 50_000, "p1")
	if err != nil {
		t.Fatal(err)
	}
	payment := f.Lines[0].ID
	_, err = post("refund", 50_001, "")
	refused(err, "too_much", "at most ₦50,000")
	if _, err = post("refund", 20_000, "r1"); err != nil {
		t.Fatal(err)
	}
	if f, err = post("refund", 20_000, "r1"); err != nil || !f.Repeated || f.RefundsKobo != 20_000_00 { // sent twice
		t.Fatalf("%+v %v", f, err)
	}
	_, err = post("refund", 25_000, "r1") // the same number for something else
	refused(err, "conflict", "used for something else")
	_, err = post("payment", 20_000, "r1")
	refused(err, "conflict", "used for something else")
	_, err = post("refund", 30_001, "")
	refused(err, "too_much", "at most ₦30,000")

	// Eight desks give back ₦10,000 each at the same moment; three may.
	start, done := make(chan struct{}), make(chan error, 8)
	for range 8 {
		go func() {
			<-start
			_, err := post("refund", 10_000, "")
			done <- err
		}()
	}
	close(start)
	went := 0
	for range 8 {
		if err := <-done; err == nil {
			went++
		} else {
			refused(err, "too_much", "")
		}
	}
	f, err = h.Folio(ctx, b.Ref)
	if err != nil || went != 3 || f.RefundsKobo != f.PaymentsKobo {
		t.Fatalf("%d refunds went: %+v %v", went, f, err)
	}
	_, err = h.VoidFolioLine(ctx, b.Ref, payment, "typed twice", by)
	refused(err, "too_much", "Void that refund first")
	for _, l := range f.Lines {
		if l.Kind == "refund" {
			if _, err := h.VoidFolioLine(ctx, b.Ref, l.ID, "typed twice", by); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := h.VoidFolioLine(ctx, b.Ref, payment, "typed twice", by); err != nil {
		t.Fatal(err)
	}
}
