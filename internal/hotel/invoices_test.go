package hotel

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestInvoices(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	h.SetInvoiceSettings(ctx, InvoiceSettings{Header: "12 Marina Road, Lagos\nTel 0803 000 0000", Footer: "Pay to GTBank 0123456789", ReceiptWidth: 58})
	by := Actor{Name: "Amaka"}
	b, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 5_000_00}, by)

	inv, err := h.CreateInvoice(ctx, b.Ref, "Zenith Oil Ltd\n5 Broad Street, Lagos", "Grand View Hotel", by)
	if err != nil {
		t.Fatal(err)
	}
	s := inv.Snapshot
	if inv.Number != "INV-2026-00001" || inv.Status != "unpaid" || inv.TotalKobo != 55_000_00 || inv.BalanceKobo != 55_000_00 ||
		s.Hotel != "Grand View Hotel" || s.Footer != "Pay to GTBank 0123456789" || s.IssuedOn != "2026-12-12" ||
		len(s.Folio.Lines) != 1 || s.Folio.Booking.Guest.Name != guest.Name {
		t.Fatalf("invoice: %+v snapshot %+v", inv, s)
	}

	// The invoice is a snapshot: later changes to the bill don't touch it.
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Bar", AmountKobo: 7_000_00}, by)
	if again, _ := h.GetInvoice(ctx, inv.Number); again.TotalKobo != 55_000_00 || len(again.Snapshot.Folio.Lines) != 1 {
		t.Fatalf("invoice changed with the bill: %+v", again)
	}

	// Voided lines never appear; a settled bill gives a paid invoice.
	f, _ := h.Folio(ctx, b.Ref)
	h.VoidFolioLine(ctx, b.Ref, f.Lines[1].ID, "wrong room", by)
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 55_000_00}, by)
	inv2, _ := h.CreateInvoice(ctx, b.Ref, "", "Grand View Hotel", by)
	if inv2.Number != "INV-2026-00002" || inv2.Status != "paid" || inv2.PaidAt == "" || len(inv2.Snapshot.Folio.Lines) != 2 {
		t.Fatalf("paid invoice: %+v lines %+v", inv2, inv2.Snapshot.Folio.Lines)
	}

	// Paid / unpaid / void, and void is final; its number is never reused.
	if _, err := h.SetInvoiceStatus(ctx, inv.Number, "void", ""); CodeOf(err) != "invalid" {
		t.Fatalf("void without a reason: %v", err)
	}
	if got, _ := h.SetInvoiceStatus(ctx, inv.Number, "paid", ""); got.Status != "paid" || got.PaidAt == "" {
		t.Fatalf("mark paid: %+v", got)
	}
	if got, _ := h.SetInvoiceStatus(ctx, inv.Number, "unpaid", ""); got.Status != "unpaid" || got.PaidAt != "" {
		t.Fatalf("mark unpaid: %+v", got)
	}
	if got, _ := h.SetInvoiceStatus(ctx, inv.Number, "void", "bill changed after it was made"); got.Status != "void" {
		t.Fatalf("void: %+v", got)
	}
	if _, err := h.SetInvoiceStatus(ctx, inv.Number, "paid", ""); CodeOf(err) != "bad_state" {
		t.Fatalf("changed a void invoice: %v", err)
	}
	if inv3, _ := h.CreateInvoice(ctx, b.Ref, "", "Grand View Hotel", by); inv3.Number != "INV-2026-00003" {
		t.Fatalf("number after a void: %s", inv3.Number)
	}

	// Online bookings waiting for payment can't be invoiced.
	held, _ := h.Hold(ctx, HoldRequest{RequestID: "h1", RoomTypeID: rooms[1].RoomTypeID, CheckIn: "2026-12-20", CheckOut: "2026-12-21", Guest: guest}, time.Hour)
	if _, err := h.CreateInvoice(ctx, held.Ref, "", "x", by); CodeOf(err) != "bad_state" {
		t.Fatalf("invoiced a hold: %v", err)
	}

	// Lists: by status, by booking, by date.
	if l, _ := h.ListInvoices(ctx, "", "", "void", ""); len(l) != 1 || l[0].Number != inv.Number {
		t.Fatalf("void list: %+v", l)
	}
	if l, _ := h.ListInvoices(ctx, "", "", "", b.Ref); len(l) != 3 || l[0].Number != "INV-2026-00003" || l[0].Snapshot != nil {
		t.Fatalf("booking list: %+v", l)
	}
	if l, _ := h.ListInvoices(ctx, "2026-12-13", "2026-12-31", "", ""); len(l) != 0 {
		t.Fatalf("date filter: %+v", l)
	}
	if _, err := h.ListInvoices(ctx, "2026-12-31", "2026-12-01", "", ""); CodeOf(err) != "invalid" {
		t.Fatalf("backwards dates: %v", err)
	}

	// A new year starts again at 1.
	c.t = time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	if inv4, _ := h.CreateInvoice(ctx, b.Ref, "", "Grand View Hotel", by); inv4.Number != "INV-2027-00001" {
		t.Fatalf("new year: %s", inv4.Number)
	}

	// The VPS copy has the invoices and their snapshots.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if got, err := dst.GetInvoice(ctx, "INV-2026-00002"); err != nil || got.Snapshot.Folio.PaymentsKobo != 55_000_00 {
		t.Fatalf("replica invoice: %v %+v", err, got)
	}
	if st, _ := h.GetInvoiceSettings(ctx); st.ReceiptWidth != 58 || st.Header == "" {
		t.Fatalf("settings: %+v", st)
	}
	if _, err := h.SetInvoiceSettings(ctx, InvoiceSettings{ReceiptWidth: 70}); CodeOf(err) != "invalid" {
		t.Fatalf("70 mm paper accepted: %v", err)
	}
}

// Two desks making invoices at the same moment never share or skip a number.
func TestInvoiceNumbersUnderLoad(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	b, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13", Guest: guest})
	var wg sync.WaitGroup
	var mu sync.Mutex
	var numbers []string
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inv, err := h.CreateInvoice(ctx, b.Ref, "", "Hotel", Actor{Name: "desk"})
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			numbers = append(numbers, inv.Number)
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Strings(numbers)
	for i, n := range numbers {
		if want := fmt.Sprintf("INV-2026-%05d", i+1); n != want {
			t.Fatalf("number %d is %s, want %s (all: %v)", i, n, want, numbers)
		}
	}
}
