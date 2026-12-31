package hotel

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBankReviewRejectsAmbiguousInput(t *testing.T) {
	for name, text := range map[string]string{
		"empty sign": "Date,Amount\n01/12/2026,500\n02/12/2026,()\n",
		"shifted":    "Date,Amount\n01/12/2026,1,500.00\n",
		"two prices": "Date,Amount,Amount\n01/12/2026,1,500\n",
		"two modes":  "Date,Debit,Credit,Amount\n01/12/2026,,20,500\n",
		"partial":    "Date,Amount,Balance\n01/12/2026,1,500\n02/12/2026,2,\n",
		"bad date":   "Date,Details,Amount\n01/12/2026,paid,50\nunknown,balance of rent,300\n",
		"unclosed":   "Date,Amount,Details\n01/12/2026,500,\"truncated\n",
		"width":      "Date,Amount\n01/12/2026,1" + strings.Repeat(",", 5000),
	} {
		if f, err := ReadBankFile(text); err == nil && f.Bad == 0 {
			t.Errorf("%s accepted", name)
		}
	}
	// Concatenating the two pieces of evidence would conflate these rows.
	f, err := ReadBankFile("Date,Amount,Ref,Details\n01/12/2026,100,AB,C\n01/12/2026,100,A,BC\n01/12/2026,100,A,BC\n")
	if err != nil || f.Bad != 0 || len(f.Lines) != 3 || f.Repeats != 1 {
		t.Fatal("reference boundaries", f.Repeats, err)
	}
}

func TestBankReviewRejectsShiftedBalances(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)})
	n := NewStatement{Account: "transfer", From: "2026-12-01", To: "2026-12-02", Text: "Date,Amount,Balance\n01/12/2026,100,300\n"}
	for _, opening := range []int64{math.MinInt64, 10000} {
		n.OpeningKobo, n.ClosingKobo = opening, opening+10000
		if _, err := h.AddBankStatement(ctx, n, accountant); err == nil {
			t.Fatal("accepted an opening that disagreed with the file")
		}
	}
	list, err := h.BankStatements(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal("refusal left a statement", err)
	}
}

func TestOwedSnapshotAgainstFolio(t *testing.T) {
	ctx := context.Background()
	h := newTestHotel(t, &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)})
	seed(t, h, "101")
	if _, err := h.SaveTax(ctx, Tax{Name: "Fixture", RateBP: 750, AppliesTo: "all", InBarPrices: true, Active: true}); err != nil {
		t.Fatal(err)
	}
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest, CheckInNow: true, By: accountant})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []FolioLine{
		{Kind: "charge", Description: "Laundry", AmountKobo: 34567},
		{Kind: "payment", Method: "cash", AmountKobo: 20000},
		{Kind: "refund", Method: "cash", AmountKobo: 500, Description: "Correction"},
	} {
		if _, err := h.AddFolioLine(ctx, b.Ref, l, accountant); err != nil {
			t.Fatal(err)
		}
		want, err := folioTotals(h.db, b.ID, b.Status)
		if err != nil {
			t.Fatal(err)
		}
		rows, total, err := h.MoneyOwed(ctx)
		if err != nil || len(rows) != 1 || rows[0].Booking.Ref != b.Ref || total != want.BalanceKobo || rows[0].BalanceKobo != total {
			t.Fatal(total, want.BalanceKobo, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := h.MoneyOwed(cancelled); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func bankFixture(n int) ([]CheckedLine, []BankEntry) {
	rows := make([]CheckedLine, n)
	entries := make([]BankEntry, n)
	for i := range rows {
		ref := fmt.Sprintf("NIP%07d", i)
		day := addDays("2026-12-01", i%21)
		rows[i] = CheckedLine{BankLine: BankLine{Date: day, Kobo: 350000, Reference: ref}, Left: 350000}
		entries[i] = BankEntry{Source: "payment:" + strconv.Itoa(i), Kind: "payment", Date: day, Memo: "Desk, " + ref, Left: 350000}
	}
	return rows, entries
}

func TestBankReviewParity(t *testing.T) {
	rows, entries := bankFixture(120)
	for i := range rows {
		switch i % 7 {
		case 0:
			rows[i].Reference = ""
		case 1:
			entries[i].Kind = "held"
		case 2:
			rows[i].Left--
		case 3:
			rows[i].Reference = rows[i+1].Reference
		case 5:
			rows[i].Date = "2026-01-01"
		case 6:
			entries[i].Left--
		}
	}
	want := append([]CheckedLine(nil), rows...)
	originalOffers(want, entries)
	offers(rows, entries)
	if !reflect.DeepEqual(rows, want) {
		t.Fatal("bank offers changed")
	}
}

func BenchmarkBankReview(b *testing.B) {
	rows, entries := bankFixture(250)
	for _, tc := range []struct {
		name string
		run  func([]CheckedLine, []BankEntry)
	}{{"baseline", originalOffers}, {"candidate", offers}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				tc.run(rows, entries)
			}
		})
	}
}

// originalReference says whether a line and an entry name the same thing: the
// booking or order code, or a slip number of six letters or more. A word
// with no figure in it, like TRANSFER, says nothing.
func originalReference(l BankLine, e BankEntry) bool {
	slip := func(s string) bool { return len(s) >= 6 && strings.ContainsAny(s, "0123456789") }
	line := letters(l.Reference) + "|" + letters(l.Details)
	if own := letters(l.Reference); slip(own) && strings.Contains(letters(e.Ref)+"|"+letters(e.Memo), own) {
		return true
	}
	if code := letters(e.Ref); len(code) >= 6 && strings.Contains(line, code) {
		return true
	}
	return slices.ContainsFunc(strings.FieldsFunc(e.Memo, func(r rune) bool { return r == ',' || r == ' ' || r == ':' }), func(word string) bool {
		w := letters(word)
		return slip(w) && strings.Contains(line, w)
	})
}

// offers finds, for each line with nothing matched, the one entry of the
// same amount that fits, when only one does and it fits no other line.
func originalOffers(rows []CheckedLine, entries []BankEntry) {
	byKobo := map[int64][]int{}
	for i, e := range entries {
		byKobo[e.Left] = append(byKobo[e.Left], i)
	}
	fits := make([]int, len(rows))
	wanted := map[int]int{}
	for i := range rows {
		l := &rows[i]
		fits[i] = -1
		if l.Left != l.Kobo {
			continue
		}
		var sure, near []int
		for _, j := range byKobo[l.Kobo] {
			e := entries[j]
			if e.Kind == "held" {
				continue
			}
			if originalReference(l.BankLine, e) {
				sure = append(sure, j)
			} else if e.Date >= addDays(l.Date, -bankAfter) && e.Date <= addDays(l.Date, bankAfter) {
				near = append(near, j)
			}
		}
		switch {
		case len(sure) == 1:
			fits[i], l.Sure = sure[0], true
		case len(sure) > 1:
			l.Several = len(sure)
		case len(near) == 1:
			fits[i] = near[0]
		case len(near) > 1:
			l.Several = len(near)
		}
		if fits[i] >= 0 {
			wanted[fits[i]]++
		}
	}
	for i, j := range fits {
		if j < 0 {
			continue
		}
		if wanted[j] > 1 { // two lines want the same entry
			rows[i].Sure, rows[i].Several = false, wanted[j]
			continue
		}
		rows[i].Offer = entries[j].Source
	}
}

func TestStatementsAcrossThirtyFiveCloses(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC)
	c := &clock{start}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	postJournal(t, h, "opening", "2024-01-01", "Opening", "transfer", 1000000, "std:capital", -1000000)
	c.t = start.AddDate(0, 35, 0)
	postJournal(t, h, "general", "2024-02-29", "Leap day", "exp:rent", 12345, "transfer", -12345)
	before := statementsOK(t, h, "2024-02-01", "2024-03-01")
	if before.CashClosing != 987655 || before.NetProfit.Kobo != -12345 {
		t.Fatal("unexpected leap month totals", before.CashClosing, before.NetProfit.Kobo)
	}
	var first, last int64
	for i := range 35 {
		from := start.AddDate(0, i, 0).Format(dateLayout)
		to := start.AddDate(0, i+1, 0).Format(dateLayout)
		closed, err := h.CloseMonth(ctx, from, to, "", owner)
		if err != nil {
			t.Fatal(from, err)
		}
		if i == 0 {
			first = closed.ID
		}
		last = closed.ID
	}
	if _, err := h.ReopenMonth(ctx, first, "Not the latest month", owner); err == nil {
		t.Fatal("reopened an earlier close")
	}
	if _, err := h.ReopenMonth(ctx, last, " ", owner); err == nil {
		t.Fatal("reopened without a reason")
	}
	if _, err := h.ReopenMonth(ctx, last, "Recheck November", owner); err != nil {
		t.Fatal(err)
	}
	after := statementsOK(t, h, "2024-02-01", "2024-03-01")
	if after.State != "closed" || !reflect.DeepEqual(before.Trial, after.Trial) || before.NetProfit != after.NetProfit || before.CashClosing != after.CashClosing {
		t.Fatal("closing changed the financial results")
	}
}

func TestBankFileFatalErrorDiscardsPrefix(t *testing.T) {
	text := "Date,Amount,Details\n01/12/2026,100,rent\n02/12/2026,300,\"unfinished"
	f, err := ReadBankFile(text)
	if err == nil || len(f.Lines) != 0 || f.InKobo != 0 || f.From != "" {
		t.Fatal("malformed file returned a partial statement")
	}
}
