package hotel

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"hms/internal/store"
)

func walkIn(t *testing.T, h *Hotel, room, name, out string, deposit int64) Booking {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := h.db.QueryRow(`SELECT id FROM rooms WHERE number = ?`, room).Scan(&id); err != nil {
		t.Fatal(err)
	}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id, CheckIn: h.Today(), CheckOut: out, CheckInNow: true,
		Guest: Guest{Name: name, Phone: "+2348030000000"}, DepositKobo: deposit, DepositMethod: "cash"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// One tap sent many times (a bad network) is recorded once, also when the
// copies arrive together.
func TestPaymentRequestRecordedOnce(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	b := walkIn(t, h, "101", "Ada Obi", "2026-12-03", 0)
	pay := FolioLine{Kind: "payment", Method: "cash", AmountKobo: 20_000_00, RequestID: "tap-1"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	added := 0
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, err := h.AddFolioLine(ctx, b.Ref, pay, Actor{Name: "chika"})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			} else if !f.Repeated {
				added++
			}
			if f.PaymentsKobo != 20_000_00 {
				t.Errorf("payments %d, want 2000000", f.PaymentsKobo)
			}
		}()
	}
	wg.Wait()
	if added != 1 {
		t.Errorf("recorded %d times, want once", added)
	}
	pay.RequestID = "tap-2" // a second, real payment of the same amount
	f, err := h.AddFolioLine(ctx, b.Ref, pay, Actor{})
	if err != nil || f.Repeated || f.PaymentsKobo != 40_000_00 {
		t.Errorf("second payment: %v repeated %v paid %d", err, f.Repeated, f.PaymentsKobo)
	}
	// The same slip number again: nothing added, and the answer says so.
	slip := FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 5_000_00, Reference: "GTB 1"}
	if f, err = h.AddFolioLine(ctx, b.Ref, slip, Actor{}); err != nil || f.Repeated {
		t.Fatalf("slip: %v %v", err, f.Repeated)
	}
	if f, err = h.AddFolioLine(ctx, b.Ref, slip, Actor{}); err != nil || !f.Repeated || f.PaymentsKobo != 45_000_00 {
		t.Errorf("slip again: %v repeated %v paid %d", err, f.Repeated, f.PaymentsKobo)
	}
	if _, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 1, RequestID: strings.Repeat("x", 65)}, Actor{}); err == nil {
		t.Error("an endless request id was accepted")
	}
}

// The cashier's list must owe exactly what each bill says, taxes included.
func TestOpenBillsMatchTheBills(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	var nums []string
	for i := range 30 {
		nums = append(nums, fmt.Sprint(101+i))
	}
	seed(t, h, nums...)
	if _, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true, EffectiveFrom: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveTax(ctx, Tax{Name: "State", RateBP: 500, AppliesTo: "rooms", Active: true, EffectiveFrom: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	refs := map[string]int64{}
	for i, n := range nums {
		b := walkIn(t, h, n, fmt.Sprintf("Guest %02d", i), "2026-12-03", int64(i)*3_000_00)
		for _, l := range []FolioLine{{Kind: "charge", AmountKobo: int64(i)*777 + 1, Description: "Laundry"},
			{Kind: "charge", AmountKobo: 1_234_57, Description: "Bar", Reference: "ORD-" + n}, {Kind: "discount", AmountKobo: int64(i)*11 + 5, Description: "Regular"}} {
			if _, err := h.AddFolioLine(ctx, b.Ref, l, Actor{}); err != nil {
				t.Fatal(err)
			}
		}
		f, err := h.Folio(ctx, b.Ref)
		if err != nil {
			t.Fatal(err)
		}
		refs[b.Ref] = f.BalanceKobo
	}
	var owing int
	var sum int64
	for _, v := range refs {
		if v > 0 {
			owing++
			sum += v
		}
	}
	seen := map[string]bool{}
	last := int64(1 << 60)
	for page := 1; page <= 2; page++ {
		l, err := h.OpenBills(ctx, "", false, page, 0)
		if err != nil {
			t.Fatal(err)
		}
		if l.Total != 30 || l.Owing != owing || l.OwingKobo != sum || l.Size != BillsPage || len(l.Bills) != []int{25, 5}[page-1] {
			t.Fatalf("page %d: %d bills, total %d, owing %d/%d, %d/%d", page, len(l.Bills), l.Total, l.Owing, owing, l.OwingKobo, sum)
		}
		for _, b := range l.Bills {
			if seen[b.Ref] || b.BalanceKobo != refs[b.Ref] || b.BalanceKobo > last {
				t.Errorf("%s: balance %d, the bill says %d (seen %v)", b.Ref, b.BalanceKobo, refs[b.Ref], seen[b.Ref])
			}
			seen[b.Ref], last = true, b.BalanceKobo
		}
	}
	// A page past the end is the last page; a small page works; search works.
	if l, _ := h.OpenBills(ctx, "", false, 99, 8); l.Page != 4 || len(l.Bills) != 6 {
		t.Errorf("past the end: page %d with %d", l.Page, len(l.Bills))
	}
	if l, _ := h.OpenBills(ctx, "Guest 07", false, 1, 0); l.Total != 1 || l.Bills[0].Guest != "Guest 07" {
		t.Errorf("search: %+v", l)
	}
	if l, _ := h.OpenBills(ctx, "nobody%", true, 1, 0); l.Total != 0 || l.Bills == nil {
		t.Errorf("no match: %+v", l)
	}
	// Paid and left: off the list. Left owing: stays for 60 days.
	l, _ := h.OpenBills(ctx, "", true, 1, 2)
	paid, owes := l.Bills[0], l.Bills[1]
	if _, err := h.AddFolioLine(ctx, paid.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: paid.BalanceKobo}, Actor{Name: "chika"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{paid.Ref, owes.Ref} {
		if _, err := h.CheckOut(ctx, r, true); err != nil {
			t.Fatal(err)
		}
	}
	find := func(ref string) int { l, _ := h.OpenBills(ctx, ref, false, 1, 0); return l.Total }
	if find(paid.Ref) != 0 || find(owes.Ref) != 1 {
		t.Errorf("after leaving: paid %d, owing %d", find(paid.Ref), find(owes.Ref))
	}
	c.advance(61 * 24 * time.Hour)
	if find(owes.Ref) != 0 {
		t.Error("a 61-day-old debt is still on the desk's list")
	}
	p, err := h.ListBillPayments(ctx, "", 1)
	if err != nil || p.Total != 30 || len(p.Payments) != BillsPage || p.Payments[0].StaffName != "chika" || p.Payments[0].AmountKobo != paid.BalanceKobo {
		t.Errorf("payments: %v total %d, %d rows, first %+v", err, p.Total, len(p.Payments), p.Payments[0])
	}
	if p, _ = h.ListBillPayments(ctx, "", 9); p.Page != 2 || len(p.Payments) != 5 {
		t.Errorf("payments past the end: page %d with %d", p.Page, len(p.Payments))
	}
}

// A hotel that already has bills gets the new column with nothing changed.
func TestBillRequestMigrationKeepsBills(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.db")
	old := fstest.MapFS{}
	fs.WalkDir(migrationsFS, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(name, "0035_") {
			b, _ := fs.ReadFile(migrationsFS, name)
			old[filepath.Base(name)] = &fstest.MapFile{Data: b}
		}
		return err
	})
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db, old); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO room_types (id, name, rate_kobo, updated_at) VALUES (1, 'Standard', 2500000, '2026-11-01T00:00:00Z')`,
		`INSERT INTO rooms (id, number, room_type_id, updated_at) VALUES (1, '101', 1, '2026-11-01T00:00:00Z')`, `INSERT INTO guests (id, name, updated_at) VALUES (1, 'Ada', '2026-11-01T00:00:00Z')`,
		`INSERT INTO bookings (id, ref, room_id, guest_id, check_in, check_out, total_kobo, status, source, created_at, updated_at)
			VALUES (1, 'BK-OLD', 1, 1, '2026-11-30', '2026-12-02', 5000000, 'checked_in', 'desk', '2026-11-30T09:00:00Z', '2026-11-30T09:00:00Z')`,
		`INSERT INTO folio_lines (booking_id, kind, description, amount_kobo, method, reference, created_at, updated_at) VALUES
			(1, 'payment', '', 1000000, 'cash', '', '2026-11-30T09:00:00Z', '2026-11-30T09:00:00Z'), (1, 'payment', '', 1000000, 'cash', '', '2026-11-30T10:00:00Z', '2026-11-30T10:00:00Z')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err, q)
		}
	}
	db.Close()
	h, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Now = func() time.Time { return time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC) }
	l, err := h.OpenBills(context.Background(), "", true, 1, 0)
	if err != nil || l.Total != 1 || l.Bills[0].BalanceKobo != 30_000_00 {
		t.Errorf("%v %+v", err, l)
	}
}

// T57: what each guest in the hotel owes, from one query, in exact kobo and
// the same as each guest's bill.
func TestInHouseOwing(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101", "102", "103", "104")
	if _, err := h.SaveTax(ctx, Tax{Name: "State", RateBP: 500, AppliesTo: "rooms", Active: true, EffectiveFrom: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}
	// Nobody in yet: nothing owed, and an empty list rather than null.
	if o, err := h.InHouseOwing(ctx); err != nil || o.Count != 0 || o.Kobo != 0 || o.Guests == nil {
		t.Fatalf("empty hotel: %+v %v", o, err)
	}
	ada := walkIn(t, h, "101", "Ada", "2026-12-03", 10_000_00) // 2 nights ₦50,000 + 5% = ₦52,500; paid ₦10,000
	walkIn(t, h, "102", "Bola", "2026-12-02", 26_250_00)       // ₦26,250 all paid
	chidi := walkIn(t, h, "103", "Chidi", "2026-12-02", 0)     // ₦26,250, nothing paid yet
	walkIn(t, h, "104", "Dayo", "2026-12-02", 30_000_00)       // paid ₦3,750 too much
	add := func(ref string, l FolioLine) {
		if _, err := h.AddFolioLine(ctx, ref, l, Actor{Name: "chika"}); err != nil {
			t.Fatal(err)
		}
	}
	add(ada.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 3_500_00}) // no tax on extras here
	add(chidi.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 6_250_00})

	o, err := h.InHouseOwing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if o.Count != 2 || o.Kobo != 66_000_00 || len(o.Guests) != 2 ||
		o.Guests[0].Ref != ada.Ref || o.Guests[0].BalanceKobo != 46_000_00 ||
		o.Guests[1].Ref != chidi.Ref || o.Guests[1].BalanceKobo != 20_000_00 {
		t.Fatalf("owing: %+v", o)
	}
	for _, g := range o.Guests {
		if f, err := h.Folio(ctx, g.Ref); err != nil || f.BalanceKobo != g.BalanceKobo {
			t.Errorf("%s: list says %d, the bill says %d (%v)", g.Guest, g.BalanceKobo, f.BalanceKobo, err)
		}
	}
}
