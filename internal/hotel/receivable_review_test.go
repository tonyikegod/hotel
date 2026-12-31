package hotel

import (
	"context"
	"math"
	"strconv"
	"testing"
	"time"
)

func TestReceivableBoundaries(t *testing.T) {
	ctx := context.Background()
	end := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	p := position{nets: map[string]int64{"guests": 931}, guests: map[string]int64{"stay": 1000, "advance": -100}}
	var items []OpenItem
	for i, days := range []int{-1, 0, 1, 30, 31, 60, 61, 90, 91, 120} {
		items = append(items, OpenItem{"hotel", "stay", strconv.Itoa(i), "2024-03-01", end.AddDate(0, 0, -days).Format(dateLayout), 90, i == 9})
	}
	r, err := reviewGuestControl(ctx, "hotel", end, p, items)
	if err != nil || r.Current != 180 || r.Days1To30 != 180 || r.Days31To60 != 180 || r.Days61To90 != 180 || r.Older != 90 || r.Disputed != 90 || r.UnknownDue != 100 || r.Advances != 100 || r.Unassigned != 31 {
		t.Fatal(r, err)
	}
	if r.Control != r.Current+r.Days1To30+r.Days31To60+r.Days61To90+r.Older+r.Disputed+r.UnknownDue-r.Advances+r.Unassigned {
		t.Fatal("guest control differs")
	}
	for _, change := range []func(*OpenItem){
		func(x *OpenItem) { x.Property = "other" },
		func(x *OpenItem) { x.AsOf = "2024-02-29" },
		func(x *OpenItem) { x.Document = items[0].Document },
		func(x *OpenItem) { x.Ref = "advance" },
		func(x *OpenItem) { x.Kobo = 101 },
		func(x *OpenItem) { x.Due = "2024-02-30" },
	} {
		extra := items[0]
		extra.Document = "new"
		change(&extra)
		if _, err := reviewGuestControl(ctx, "hotel", end, p, append(items, extra)); err == nil {
			t.Fatal("accepted an invalid allocation")
		}
	}
	p.guests["advance"] = math.MinInt64
	if _, err := reviewGuestControl(ctx, "hotel", end, p, nil); err == nil {
		t.Fatal("accepted overflowing advance")
	}
}

func TestReceivableCutoff(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-03", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	c.advance(24 * time.Hour)
	if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 60_000_00}, accountant); err != nil {
		t.Fatal(err)
	}
	before, err := h.ReviewReceivables(ctx, "hotel", "2026-12-01", nil)
	if err != nil || before.UnknownDue != 25_000_00 || before.Control != 25_000_00 {
		t.Fatal(before, err)
	}
	after, err := h.ReviewReceivables(ctx, "hotel", "2026-12-02", nil)
	if err != nil || after.Advances != 10_000_00 || after.UnknownDue != 0 || after.Control != -10_000_00 {
		t.Fatal(after, err)
	}
	if _, err := h.ReviewReceivables(ctx, "hotel", "2026-12-03", nil); err == nil {
		t.Fatal("accepted future cutoff")
	}
}
