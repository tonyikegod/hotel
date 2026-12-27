package hotel

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"time"
)

func booksOK(t *testing.T, h *Hotel, from, to string) Books {
	t.Helper()
	b, err := h.Books(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	if b.DebitKobo != b.CreditKobo {
		t.Fatalf("debits %d, credits %d", b.DebitKobo, b.CreditKobo)
	}
	for _, c := range b.Checks {
		if !c.OK {
			t.Errorf("%s to %s, %s: books %d, report %d", from, to, c.Name, c.BooksKobo, c.ReportKobo)
		}
	}
	var income, expenses int64
	for _, d := range b.Days {
		income, expenses = income+d.IncomeKobo, expenses+d.ExpensesKobo
	}
	if income != b.IncomeKobo || expenses != b.ExpensesKobo {
		t.Errorf("the days add up to %d and %d, the period is %d and %d", income, expenses, b.IncomeKobo, b.ExpensesKobo)
	}
	return b
}

func netOf(b Books, name string) int64 {
	for _, a := range b.Accounts {
		if a.Name == name {
			return a.NetKobo
		}
	}
	return 0
}

// guestNets adds up what each booking's entries did to the guest accounts.
func guestNets(list []JournalEntry, charged map[string]string) map[string]int64 {
	out := map[string]int64{}
	for _, e := range list {
		ref := e.Ref
		if e.Kind == "sale" {
			ref = charged[e.Ref]
		}
		for _, l := range e.Lines {
			if l.Key == "guests" {
				out[ref] += l.Kobo
			}
		}
	}
	return out
}

func TestBooksOneStay(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 7, Name: "Desk"}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true})
	must(err)
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	wine, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Wine", PriceKobo: 10_750_00, Active: true})

	// Two nights at ₦25,000, a ₦20,000 deposit, laundry ₦2,000, wine on the
	// room and wine paid in cash with ₦750 off.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true})
	must(err)
	_, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: 20_000_00}, desk)
	must(err)
	_, err = h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 2_000_00}, desk)
	must(err)
	o, _ := h.OpenOrder(ctx, bar.ID, "T1", desk)
	_, err = h.AddToOrder(ctx, o.Ref, wine.ID, 1, "", desk)
	must(err)
	_, err = h.ChargeOrderToRoom(ctx, o.Ref, b.Ref, desk)
	must(err)
	o2, _ := h.OpenOrder(ctx, bar.ID, "T2", desk)
	_, err = h.AddToOrder(ctx, o2.Ref, wine.ID, 1, "", desk)
	must(err)
	_, err = h.DiscountOrder(ctx, o2.Ref, 750_00, 0, "Regular", desk)
	must(err)
	_, err = h.PayOrder(ctx, o2.Ref, "cash", desk)
	must(err)
	_, err = h.AddExpense(ctx, Expense{Date: "2026-12-12", Category: "Diesel", AmountKobo: 5_000_00}, desk)
	must(err)

	d := booksOK(t, h, "2026-12-12", "2026-12-13")
	// VAT: 7.5% of (25,000 + 2,000) = 2,025 on the bill; 750 inside the wine
	// on the room; 10,000 × 7.5 ÷ 107.5 = 697.67 inside the wine paid in cash.
	for name, want := range map[string]int64{
		"Rooms - Standard": -25_000_00, "Other Guest Charges": -2_000_00, "VAT Payable": -(2_025_00 + 750_00 + 697_67),
		"Hotel Bank Account": 20_000_00, "Cash on Hand": 10_000_00 - 5_000_00, "Bar Discounts": 750_00, "Diesel": 5_000_00,
		"Sales - Bar":    -(10_000_00 + 10_750_00 - 697_67),
		"Guest Accounts": 25_000_00 + 2_000_00 + 2_025_00 + 10_750_00 - 20_000_00,
	} {
		if got := netOf(d, name); got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}

	// The second night isn't counted until it comes. Then the guest accounts
	// match the bill.
	c.advance(24 * time.Hour)
	f, _ := h.Folio(ctx, b.Ref)
	all := booksOK(t, h, "2026-12-01", "2027-01-01")
	if all.Upto != "2026-12-13" || netOf(all, "Guest Accounts") != f.BalanceKobo {
		t.Fatalf("guest accounts %d, bill %d (%+v)", netOf(all, "Guest Accounts"), f.BalanceKobo, all)
	}

	// Taking the wine off the bill leaves the sale, and shows it cancelled.
	var id int64
	for _, l := range f.Lines {
		if l.Reference == o.Ref {
			id = l.ID
		}
	}
	_, err = h.VoidFolioLine(ctx, b.Ref, id, "Not theirs", desk)
	must(err)
	f, _ = h.Folio(ctx, b.Ref)
	all = booksOK(t, h, "2026-12-01", "2027-01-01")
	if netOf(all, "Guest Accounts") != f.BalanceKobo || netOf(all, "Bar Charges Cancelled") != 10_750_00 {
		t.Fatalf("after the void: %+v, bill %d", all.Accounts, f.BalanceKobo)
	}
}

// Whatever a month brings, every entry balances, each guest's entries add up
// to their bill, any split of the month gives the same totals, and the books
// agree with the reports.
func TestBooksAgreeWithEveryBill(t *testing.T) {
	for seedNo := int64(1); seedNo <= 6; seedNo++ {
		t.Run(fmt.Sprint(seedNo), func(t *testing.T) { randomMonth(t, seedNo) })
	}
}

func randomMonth(t *testing.T, seedNo int64) (*Hotel, *clock) {
	ctx := context.Background()
	r := rand.New(rand.NewSource(seedNo))
	c := &clock{time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103", "104", "105", "106")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 7, Name: "Desk"}
	h.SaveTax(ctx, Tax{Name: "VAT", RateBP: 750, AppliesTo: "all", InBarPrices: seedNo%2 == 0, Active: true})
	h.SaveTax(ctx, Tax{Name: "Service", RateBP: 333, AppliesTo: "all", Active: true})
	h.SaveTax(ctx, Tax{Name: "State levy", RateBP: 125, AppliesTo: "rooms", Active: true})
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	beer, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", PriceKobo: 1_333_33, Active: true})

	var refs []string
	charged := map[string]string{}
	methods := []string{"cash", "pos", "transfer", "other"}
	for day := 0; day < 30; day++ {
		today := h.Today()
		h.OpenShift(ctx, 10_000_00, desk)
		for n := 0; n < 9; n++ {
			c.advance(time.Minute)
			ref := ""
			if len(refs) > 0 {
				ref = refs[r.Intn(len(refs))]
			}
			switch r.Intn(9) {
			case 0, 1:
				in := addDays(today, r.Intn(3))
				b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[r.Intn(len(rooms))].ID, CheckIn: in, CheckOut: addDays(in, 1+r.Intn(5)),
					Guest: guest, CheckInNow: in == today})
				if err == nil {
					refs = append(refs, b.Ref)
				}
			case 2:
				h.AddFolioLine(ctx, ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: int64(1 + r.Intn(900_00))}, desk)
			case 3:
				h.AddFolioLine(ctx, ref, FolioLine{Kind: "discount", Description: "Sorry", AmountKobo: int64(1 + r.Intn(60_000_00))}, desk)
			case 4:
				h.AddFolioLine(ctx, ref, FolioLine{Kind: "payment", Method: methods[r.Intn(4)], AmountKobo: int64(1 + r.Intn(90_000_00))}, desk)
			case 5:
				h.AddFolioLine(ctx, ref, FolioLine{Kind: "refund", Method: "cash", AmountKobo: int64(1 + r.Intn(9_000_00))}, desk)
			case 6:
				o, err := h.OpenOrder(ctx, bar.ID, "T", desk)
				if err != nil {
					t.Fatal(err)
				}
				h.AddToOrder(ctx, o.Ref, beer.ID, 1+r.Intn(4), "", desk)
				if r.Intn(3) == 0 {
					h.DiscountOrder(ctx, o.Ref, 0, 750, "Regular", desk)
				}
				if _, err := h.ChargeOrderToRoom(ctx, o.Ref, ref, desk); err == nil {
					charged[o.Ref] = ref
				} else if _, err := h.PaySplit(ctx, o.Ref, []SplitPart{{Method: "cash"}, {Method: "pos"}, {Method: "transfer"}}, desk); err != nil {
					t.Fatal(err)
				}
			case 7:
				h.AddExpense(ctx, Expense{Date: today, Category: []string{"Diesel", "Salaries", "diesel"}[r.Intn(3)], AmountKobo: int64(1 + r.Intn(9_000_00)),
					Method: methods[r.Intn(4)]}, desk)
			case 8:
				if f, err := h.Folio(ctx, ref); err == nil && len(f.Lines) > 0 {
					h.VoidFolioLine(ctx, ref, f.Lines[r.Intn(len(f.Lines))].ID, "Mistake", desk)
				}
				if r.Intn(3) == 0 {
					h.Cancel(ctx, ref, "Changed plans")
				}
			}
		}
		if s, _ := h.CurrentShift(ctx, desk.ID); s != nil {
			h.CloseShift(ctx, s.ID, ShiftClose{CountedCashKobo: max(0, s.ExpectedCashKobo+int64(r.Intn(3)-1)*50_00), Note: "Counted twice"}, desk)
		}
		c.advance(24*time.Hour - 9*time.Minute)
	}
	c.advance(10 * 24 * time.Hour) // every stay is over
	if len(refs) < 10 {
		t.Fatalf("only %d bookings", len(refs))
	}

	month := booksOK(t, h, "2026-11-01", "2026-12-12")
	list, err := h.Journal(ctx, "2026-11-01", "2026-12-12", "", "")
	if err != nil {
		t.Fatal(err)
	}
	nets := guestNets(list, charged)
	cancelled := 0
	for _, ref := range refs {
		f, err := h.Folio(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if f.Booking.Status == "cancelled" {
			cancelled++
		}
		if nets[ref] != f.BalanceKobo {
			t.Errorf("%s (%s): the books say %d, the bill %d", ref, f.Booking.Status, nets[ref], f.BalanceKobo)
		}
	}
	if cancelled == 0 {
		t.Error("no booking was cancelled: the test covers less than it says")
	}
	whole := netsOf(list)
	parts := dayNets{}
	for d := "2026-11-01"; d < "2026-12-12"; d = addDays(d, 4) {
		p, err := h.Journal(ctx, d, min(addDays(d, 4), "2026-12-12"), "", "")
		if err != nil {
			t.Fatal(err)
		}
		booksOK(t, h, d, min(addDays(d, 4), "2026-12-12"))
		for day, m := range netsOf(p) {
			for k, v := range m {
				parts.add(day, k, v)
			}
		}
	}
	if !sameNets(whole, parts) {
		t.Error("four days at a time gives other figures than the whole month")
	}
	if month.Entries != len(list) {
		t.Errorf("%d entries, listed %d", month.Entries, len(list))
	}
	return h, c
}

func unzip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		out[f.Name] = string(b)
	}
	return out
}

func koboOf(t *testing.T, s string) int64 {
	t.Helper()
	if s == "" {
		return 0
	}
	n, err := strconv.ParseInt(strings.Replace(s, ".", "", 1), 10, 64)
	if err != nil || !strings.Contains(s, ".") {
		t.Fatalf("amount %q", s)
	}
	return n
}

func TestQuickBooksExport(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 7, Name: "Amaka"}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-04", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 75_000_00, Description: "Paid ₦75,000 \"in full\""}, desk)
	diesel, _ := h.AddExpense(ctx, Expense{Date: "2026-12-01", Category: "Diesel: generator", Description: "=1+1", AmountKobo: 9_000_00}, desk)
	c.advance(3 * 24 * time.Hour) // 4 December

	ask := AccountingExport{From: "2026-12-01", To: "2026-12-04", Format: "online", Detail: "entry", DateStyle: "dmy"}
	bad := ask
	bad.To = "2026-12-05"
	if _, err := h.ExportBooks(ctx, bad, desk); CodeOf(err) != "invalid" {
		t.Fatalf("exported today, which isn't finished: %v", err)
	}
	x, err := h.ExportBooks(ctx, ask, desk)
	if err != nil {
		t.Fatal(err)
	}
	// 3 nights, a payment and an expense.
	if x.Journals != 5 || x.StaffName != "Amaka" {
		t.Fatalf("export: %+v", x)
	}
	name, data, err := h.QuickBooksFile(ctx, x.ID)
	if err != nil || name != "QuickBooks 2026-12-01 to 2026-12-03.zip" {
		t.Fatalf("file: %v %q", err, name)
	}
	files := unzip(t, data)
	rows, err := csv.NewReader(strings.NewReader(files["2 Journal entries.csv"])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(rows[0], "|") != "Journal No.|Journal Date|Account Name|Debits|Credits|Description" {
		t.Fatalf("head: %v", rows[0])
	}
	chart, _ := csv.NewReader(strings.NewReader(files["1 Chart of accounts.csv"])).ReadAll()
	known := map[string]bool{}
	for _, a := range chart[1:] {
		known[a[1]] = true
	}
	sums := map[string]int64{}
	for _, r := range rows[1:] {
		if !known[r[2]] || strings.Contains(r[2], ":") {
			t.Errorf("account %q isn't in the chart, or has a colon", r[2])
		}
		if (r[3] == "") == (r[4] == "") {
			t.Errorf("a line needs a debit or a credit: %v", r)
		}
		sums[r[0]] += koboOf(t, r[3]) - koboOf(t, r[4])
	}
	if len(sums) != 5 || rows[1][0] != "261201-0001" || rows[1][1] != "01/12/2026" {
		t.Fatalf("journals: %v %v", sums, rows[1])
	}
	for no, net := range sums {
		if net != 0 {
			t.Errorf("journal %s is out by %d", no, net)
		}
	}
	if all := files["2 Journal entries.csv"]; strings.Contains(all, "₦") || strings.Contains(all, "Ada Obi") || strings.HasPrefix(all, "\xef") {
		t.Error("the file has a ₦, a guest's name or a byte-order mark")
	}

	// The same days can't go twice; the days after them can.
	again := ask
	again.From = "2026-12-03"
	if _, err := h.ExportBooks(ctx, again, desk); CodeOf(err) != "already_exported" {
		t.Fatalf("exported twice: %v", err)
	}
	if d, err := h.Corrections(ctx); err != nil || len(d) != 0 {
		t.Fatalf("nothing changed: %v %+v", err, d)
	}
	fix := AccountingExport{Correction: true, Format: "desktop", DateStyle: "mdy"}
	if _, err := h.ExportBooks(ctx, fix, desk); CodeOf(err) != "invalid" {
		t.Fatalf("empty correction: %v", err)
	}

	// The diesel was entered twice: voided after it was sent.
	if _, err := h.VoidExpense(ctx, diesel.ID, "Entered twice"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.QuickBooksFile(ctx, x.ID); CodeOf(err) != "bad_state" {
		t.Fatalf("a file that no longer matches what was sent: %v", err)
	}
	d, err := h.Corrections(ctx)
	if err != nil || len(d) != 1 || d[0].Date != "2026-12-01" || len(d[0].Lines) != 2 || d[0].Lines[0].Kobo != 9_000_00 || d[0].Lines[1].Kobo != -9_000_00 {
		t.Fatalf("corrections: %v %+v", err, d)
	}
	y, err := h.ExportBooks(ctx, fix, desk)
	if err != nil {
		t.Fatal(err)
	}
	_, data, err = h.QuickBooksFile(ctx, y.ID)
	if err != nil {
		t.Fatal(err)
	}
	iif := unzip(t, data)["quickbooks-desktop.iif"]
	want := "TRNS\tGENERAL JOURNAL\t12/04/2026\tCash on Hand\t9000.00\tC261201-2\tCorrection to 1 Dec 2026\r\n" +
		"SPL\tGENERAL JOURNAL\t12/04/2026\tDiesel- generator\t-9000.00\tC261201-2\tCorrection to 1 Dec 2026\r\nENDTRNS\r\n"
	if !strings.HasSuffix(iif, want) || !strings.Contains(iif, "ACCNT\tCash on Hand\tBANK\t") {
		t.Fatalf("iif:\n%s", iif)
	}
	if d, _ := h.Corrections(ctx); len(d) != 0 {
		t.Fatalf("still to correct: %+v", d)
	}

	// Undoing goes backwards: first the correction, then the export.
	if _, err := h.UndoExport(ctx, x.ID, "Not imported", desk); CodeOf(err) != "bad_state" {
		t.Fatalf("undone under a correction: %v", err)
	}
	for _, id := range []int64{y.ID, x.ID} {
		if u, err := h.UndoExport(ctx, id, "Not imported", desk); err != nil || !u.Undone {
			t.Fatalf("undo: %v %+v", err, u)
		}
	}
	if _, _, err := h.QuickBooksFile(ctx, x.ID); CodeOf(err) != "bad_state" {
		t.Fatalf("file of an undone export: %v", err)
	}
	ask.Detail, ask.Format = "day", "desktop"
	z, err := h.ExportBooks(ctx, ask, desk)
	if err != nil || z.Journals != 3 {
		t.Fatalf("export again: %v %+v", err, z)
	}
	_, data, err = h.QuickBooksFile(ctx, z.ID)
	if err != nil {
		t.Fatal(err)
	}
	var net int64
	trns := 0
	for _, l := range strings.Split(unzip(t, data)["quickbooks-desktop.iif"], "\r\n") {
		f := strings.Split(l, "\t")
		if f[0] == "TRNS" || f[0] == "SPL" {
			n := koboOf(t, strings.TrimPrefix(f[4], "-"))
			if f[4][0] == '-' {
				n = -n
			}
			net += n
		}
		if f[0] == "TRNS" {
			trns++
		}
		if f[0] == "ENDTRNS" && net != 0 {
			t.Errorf("a journal is out by %d", net)
		}
	}
	if trns != 3 {
		t.Errorf("%d journals", trns)
	}
}

func TestLongExportIsSplit(t *testing.T) {
	var list []JournalEntry
	for i := range 1500 {
		list = append(list, JournalEntry{No: fmt.Sprintf("261201-%04d", i), Date: "2026-12-01", Lines: []JournalLine{
			{Account: "Cash on Hand", Kobo: 100}, {Account: "Rooms", Kobo: -100, Memo: strings.Repeat("x", 90)}}})
	}
	parts := qboJournals(list, "dmy")
	seen := map[string]int{}
	total := 0
	for i, p := range parts {
		rows, _ := csv.NewReader(bytes.NewReader(p)).ReadAll()
		if len(rows) > qboMaxRows || len(p) > 350_000 {
			t.Errorf("part %d has %d rows, %d bytes", i, len(rows), len(p))
		}
		for _, r := range rows[1:] {
			if was, ok := seen[r[0]]; ok && was != i {
				t.Fatalf("journal %s is in two files", r[0])
			}
			seen[r[0]] = i
			total++
		}
	}
	if len(parts) < 4 || total != 3000 {
		t.Fatalf("%d parts, %d rows", len(parts), total)
	}
}

func TestAccountNames(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	h.AddExpense(ctx, Expense{Date: "2026-12-01", Category: "Cash on hand", AmountKobo: 100}, Actor{})
	h.AddExpense(ctx, Expense{Date: "2026-12-01", Category: "Diesel", AmountKobo: 100, Method: "pos"}, Actor{})
	name := func(list []LedgerAccount, key string) string {
		for _, a := range list {
			if a.Key == key {
				return a.Name
			}
		}
		return ""
	}
	list, err := h.LedgerAccounts(ctx)
	if err != nil || name(list, "exp:cash on hand") != "Cash on hand (expense)" || name(list, "cash") != "Cash on Hand" {
		t.Fatalf("an expense shares the cash account: %v %+v", err, list)
	}
	for _, bad := range []string{"Bank: main", `The "bank"`, "Diesel", "=cash"} {
		if _, err := h.SaveLedgerAccount(ctx, "cash", bad, ""); CodeOf(err) != "invalid" {
			t.Errorf("took %q: %v", bad, err)
		}
	}
	// The hotel's QuickBooks has one bank account for card and transfers.
	h.SaveLedgerAccount(ctx, "pos", "Card and Online", "1105")
	list, err = h.SaveLedgerAccount(ctx, "paystack", "Card and Online", "1105")
	if err != nil || name(list, "pos") != "Card and Online" || name(list, "paystack") != "Card and Online" {
		t.Fatalf("shared name: %v", err)
	}
	b := booksOK(t, h, "2026-12-01", "2026-12-02")
	if netOf(b, "Card and Online") != -100 {
		t.Fatalf("%+v", b.Accounts)
	}
	if list, err = h.SaveLedgerAccount(ctx, "pos", "", ""); err != nil || name(list, "pos") != "POS Card Clearing" {
		t.Fatalf("usual name back: %v", err)
	}
}
