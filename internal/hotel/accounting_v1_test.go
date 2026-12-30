package hotel

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestNumberedRejectsOverflow(t *testing.T) {
	for _, amounts := range [][]int64{{math.MaxInt64, math.MaxInt64, 2}, {math.MinInt64, math.MinInt64}, {math.MaxInt64, -math.MaxInt64, 1, -1}} {
		e := JournalEntry{Date: "2026-11-30"}
		for _, v := range amounts {
			e.add("cash", v, "")
		}
		if _, err := numbered([]JournalEntry{e}); err == nil {
			t.Errorf("accepted %v", amounts)
		}
	}
}

func TestAccountingV1Settlement(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-05", CheckOut: "2026-12-09", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "pos", AmountKobo: 10000000}, accountant)
	if err != nil {
		t.Fatal(err)
	}
	c.advance(48 * time.Hour)
	lines, err := SettlementV1("pos", 10000000, 9850000, 150000)
	if err != nil {
		t.Fatal(err)
	}
	e := AccountingEventV1{Source: AccountingSourceV1{"edge1", "settlement", "batch7", 1}, Currency: "NGN", Mapping: "v1", BusinessDate: "2026-11-30", EffectiveDate: "2026-12-01", Lines: lines}
	for _, change := range []func(*AccountingEventV1){
		func(v *AccountingEventV1) { v.Source.Property = "edge2" }, func(v *AccountingEventV1) { v.Currency = "USD" }, func(v *AccountingEventV1) { v.Mapping = "v2" }, func(v *AccountingEventV1) { v.Lines = v.Lines[:2] }, func(v *AccountingEventV1) { v.EffectiveDate = "2026-11-29" }, func(v *AccountingEventV1) { v.Source.Domain = "payment" },
	} {
		v := e
		change(&v)
		if _, err = h.ProjectAccountingV1(ctx, "edge1", v); err == nil {
			t.Fatal("accepted invalid source")
		}
	}
	j, err := h.ProjectAccountingV1(ctx, "edge1", e)
	if err != nil {
		t.Fatal(err)
	}
	if j.TotalKobo != 10000000 || j.ID != 0 {
		t.Fatal(j)
	}
	for i, want := range []AccountingLineV1{{"transfer", 9850000}, {"pos", -10000000}, {"exp:payment charges", 150000}} {
		if j.Lines[i].Key != want.Key || j.Lines[i].Kobo != want.Kobo {
			t.Fatal(j)
		}
	}
	nov := statementsOK(t, h, "2026-11-01", "2026-12-01")
	balance := func(s Statements, key string) int64 {
		for _, row := range s.Trial {
			if row.Key == key {
				return row.ClosingKobo
			}
		}
		return 0
	}
	if nov.Income.Kobo != 0 || balance(nov, "transfer") != 0 || balance(nov, "pos") != 10000000 {
		t.Fatal(nov.Income, nov.CashClosing, nov.Trial)
	}
	saved, err := h.SaveJournal(ctx, j, true, accountant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.PostJournal(ctx, saved.ID, owner); err != nil {
		t.Fatal(err)
	}
	dec := statementsOK(t, h, "2026-12-01", "2026-12-02")
	if balance(dec, "transfer") != 9850000 || balance(dec, "pos") != 0 || dec.CashClosing != 9850000 || dec.NetProfit.Kobo != -150000 || dec.Income.Kobo != 0 {
		t.Fatal(dec.CashClosing, dec.NetProfit, dec.Income)
	}
	if _, err = h.ReverseJournal(ctx, saved.ID, "2026-12-02", "Payout returned", owner); err != nil {
		t.Fatal(err)
	}
	rev := statementsOK(t, h, "2026-12-01", "2026-12-03")
	if balance(rev, "transfer") != 0 || balance(rev, "pos") != 10000000 || rev.NetProfit.Kobo != 0 {
		t.Fatal("bank reversal missing", rev.Trial, rev.NetProfit)
	}
}

func FuzzSettlementV1(f *testing.F) {
	f.Add(int64(10000000), int64(9850000), int64(150000))
	f.Add(int64(math.MinInt64), int64(0), int64(0))
	f.Fuzz(func(t *testing.T, g, n, fee int64) {
		lines, err := SettlementV1("pos", g, n, fee)
		if err != nil {
			return
		}
		if g <= 0 || n <= 0 || fee < 0 || g > maxLineKobo || n > g || fee > g || n+fee != g || len(lines) < 2 {
			t.Fatal(lines)
		}
	})
}
