package hotel

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// everything is every row of every table, so a trace left anywhere shows.
func everything(t *testing.T, h *Hotel) string {
	t.Helper()
	names := []string{}
	rows, err := h.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var n string
		must(t, rows.Scan(&n))
		names = append(names, n)
	}
	rows.Close()
	sum := sha256.New()
	for _, n := range names {
		rows, err := h.db.Query(`SELECT * FROM "` + n + `" ORDER BY 1`)
		must(t, err)
		defer rows.Close()
		cols, _ := rows.Columns()
		row, at := make([]any, len(cols)), make([]any, len(cols))
		for i := range row {
			at[i] = &row[i]
		}
		for rows.Next() {
			must(t, rows.Scan(at...))
			fmt.Fprintf(sum, "%s|%v\n", n, row)
		}
		rows.Close()
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}

// Work with money is cut off after its first write, its second, and so on,
// as by a full disk. Each time nothing of it may be left; then it is done
// again, whole, and the same tap sent once more changes nothing (T243).
func TestMoneyWorkIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	rooms, err := h.ListRooms(ctx)
	must(t, err)
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-03", Guest: Guest{Name: "Ada", Phone: "08030000001"}, CheckInNow: true})
	must(t, err)
	acme := party(t, h, Party{Kind: "company", Name: "Acme", LimitKobo: 9_000_000_00})
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	star, err := h.SaveStockItem(ctx, StockItem{Name: "Star", Unit: "bottle", Active: true})
	must(t, err)
	_, err = h.MoveStock(ctx, star.ID, "receive", 10, "", owner)
	must(t, err)
	bill := addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 900_00, Account: "exp:diesel", TheirRef: "INV 1", Memo: "Diesel"}})
	var order Purchase
	var journal Journal
	for _, x := range []struct {
		name   string
		do     func() error
		repeat bool // sent twice, it is done once
	}{
		{"a guest pays", func() error {
			_, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 5_000_00, RequestID: "pay"}, owner)
			return err
		}, true},
		{"money given back", func() error {
			_, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "refund", Method: "cash", AmountKobo: 1_000_00, RequestID: "back"}, owner)
			return err
		}, true},
		{"a bill charged to a company", func() error {
			_, _, err := h.ChargeCompany(ctx, b.Ref, acme.ID, 2_000_00, "", "LPO", "charge", false, owner)
			return err
		}, true},
		{"a supplier is paid", func() error {
			_, err := h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "payment", Date: "2026-12-01", Kobo: 400_00, Account: "transfer"},
				Settle: []PartySettle{{To: bill.ID, Kobo: 400_00}}, RequestID: "supplier", Approve: true}, true, owner)
			return err
		}, true},
		{"a supplier's credit note", func() error {
			_, err := h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "credit", Date: "2026-12-01", Kobo: 100_00, Account: "exp:diesel", TheirRef: "CN 1", Memo: "Short"},
				Settle: []PartySettle{{To: bill.ID, Kobo: 100_00}}, RequestID: "credit", Approve: true}, true, owner)
			return err
		}, true},
		{"goods ordered", func() error {
			var err error
			order, err = h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:food and drinks", Lines: []PurchaseLine{{StockItemID: star.ID, Qty: 5_000, PriceKobo: 300_00}}}, "", true, true, owner)
			return err
		}, false},
		{"goods came", func() error {
			_, err := h.ReceiveGoods(ctx, order.ID, []GoodsCame{{order.Lines[0].ID, 5_000}}, "", owner)
			return err
		}, false},
		{"the store counted and signed", func() error {
			_, err := h.SaveStockOpening(ctx, []StockOpeningLine{{Item: star.ID, Units: 15_000, Kobo: 4_500_00}}, "Bills", true, true, owner)
			return err
		}, false},
		{"a journal written", func() error {
			var err error
			journal, err = h.SaveJournal(ctx, Journal{Kind: "general", Date: "2026-12-01", Memo: "Rent", Lines: []JournalLine{{Key: "exp:rent", Kobo: 700_00}, {Key: "transfer", Kobo: -700_00}}}, true, accountant)
			return err
		}, false},
		{"and posted", func() error { _, err := h.PostJournal(ctx, journal.ID, owner); return err }, false},
		{"and turned round", func() error { _, err := h.ReverseJournal(ctx, journal.ID, "2026-12-01", "Twice", owner); return err }, false},
		{"a payment undone", func() error {
			var id int64
			h.db.QueryRow(`SELECT id FROM party_docs WHERE request_id = 'supplier'`).Scan(&id)
			_, err := h.EndPartyDoc(ctx, id, "Bounced", owner)
			return err
		}, false},
	} {
		c.advance(time.Minute)
		before := everything(t, h)
		cuts := 0
		for ; ; cuts++ {
			if _, err := h.db.Exec(fmt.Sprintf(`CREATE TRIGGER cut BEFORE INSERT ON changes WHEN (SELECT COUNT(*) FROM changes) >= %d + (SELECT COUNT(*) FROM changes WHERE seq <= %d)
				BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`, cuts, lastChange(t, h))); err != nil {
				t.Fatal(err)
			}
			err := x.do()
			h.db.Exec(`DROP TRIGGER cut`)
			if err == nil {
				break
			}
			if !strings.Contains(err.Error(), "disk is full") {
				t.Fatalf("%s: %v", x.name, err)
			}
			if everything(t, h) != before {
				t.Fatalf("%s, cut at write %d: something of it stayed", x.name, cuts+1)
			}
			if cuts > 40 {
				t.Fatal(x.name, "never ends")
			}
		}
		if cuts == 0 {
			t.Errorf("%s was never cut", x.name)
		}
		done := everything(t, h)
		if done == before {
			t.Errorf("%s did nothing", x.name)
		}
		err := x.do()
		if x.repeat && (err != nil || everything(t, h) != done) {
			t.Errorf("%s, the same tap again: %v, or it was done twice", x.name, err)
		}
		if !x.repeat && x.name != "goods ordered" && x.name != "a journal written" && x.name != "the store counted and signed" && err == nil {
			t.Errorf("%s was done twice", x.name)
		}
		booksOK(t, h, "2026-12-01", "2026-12-02")
		agesOK(t, h, "supplier", "2026-12-01")
		agesOK(t, h, "company", "2026-12-01")
	}
}

func lastChange(t *testing.T, h *Hotel) (n int64) {
	t.Helper()
	must(t, h.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM changes`).Scan(&n))
	return n
}

// What must be refused: money against a bill that was undone, the same credit
// note twice, and two people paying or giving back the last naira at once.
func TestMoneyRefusals(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	rooms, err := h.ListRooms(ctx)
	must(t, err)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	doc := func(kind string, kobo int64, ref string, to ...PartySettle) (PartyDoc, error) {
		return h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: kind, Date: "2026-12-01", Kobo: kobo, Account: map[string]string{"bill": "exp:diesel", "credit": "exp:diesel", "payment": "cash"}[kind], TheirRef: ref, Memo: "x"},
			Settle: to, Approve: true}, true, owner)
	}
	bill, err := doc("bill", 100_00, "INV 1")
	must(t, err)
	_, err = h.EndPartyDoc(ctx, bill.ID, "Wrong", owner)
	must(t, err)
	if _, err := doc("payment", 100_00, "", PartySettle{To: bill.ID, Kobo: 100_00}); err == nil {
		t.Error("money was put against a bill that was undone")
	}
	bill, err = doc("bill", 100_00, "INV 1") // the number is free again
	must(t, err)

	// Ten people settle the same bill at once: one can.
	var paid atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := doc("payment", 100_00, "", PartySettle{To: bill.ID, Kobo: 100_00}); err == nil {
				paid.Add(1)
			}
		}()
	}
	wg.Wait()
	if paid.Load() != 1 {
		t.Errorf("one bill was paid %d times", paid.Load())
	}

	// Ten people give the same guest the same money back at once.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-03", Guest: Guest{Name: "Ada", Phone: "08030000001"}, CheckInNow: true})
	must(t, err)
	_, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 5_000_00}, owner)
	must(t, err)
	var back atomic.Int32
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "refund", Method: "cash", AmountKobo: 5_000_00}, owner); err == nil {
				back.Add(1)
			} else if CodeOf(err) != "too_much" {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if back.Load() != 1 {
		t.Errorf("₦5,000 was given back %d times", back.Load())
	}
	booksOK(t, h, "2026-12-01", "2026-12-02")
	agesOK(t, h, "supplier", "2026-12-01")
}

// Reports made while staff work show one moment: accounts always agree with
// the books beside them, and both sides of the books are equal.
func TestReportsWhileStaffWork(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	stop := make(chan struct{})
	var wg sync.WaitGroup
	var wrote atomic.Int32
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, err := h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 123_45, Account: "exp:diesel", Memo: "x"}, Approve: true}, true, owner)
				if err != nil {
					t.Error(err)
					return
				}
				wrote.Add(1)
			}
		}()
	}
	for range 60 {
		r, err := h.PartyAges(ctx, "supplier", "2026-12-01")
		must(t, err)
		for _, c := range r.Checks {
			if !c.OK {
				t.Fatalf("two moments in one report: %+v", c)
			}
		}
		b, err := h.Books(ctx, "2026-12-01", "2026-12-02")
		must(t, err)
		if b.DebitKobo != b.CreditKobo {
			t.Fatalf("debits %d, credits %d", b.DebitKobo, b.CreditKobo)
		}
	}
	close(stop)
	wg.Wait()
	if wrote.Load() == 0 {
		t.Error("nothing was written meanwhile")
	}
}
