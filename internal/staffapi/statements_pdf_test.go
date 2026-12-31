package staffapi

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"

	"hms/internal/hotel"
	"hms/internal/pdfdoc"
)

func TestFigure(t *testing.T) {
	for _, x := range []struct {
		k    int64
		kobo bool
		want string
	}{{0, true, "–"}, {123_456_789_00, false, "123,456,789"}, {-1_234_05, true, "(1,234.05)"}, {5, true, "0.05"}, {-999_00, false, "(999)"}, {1_000_00, true, "1,000.00"}} {
		if got := figure(x.k, x.kobo); got != x.want {
			t.Errorf("%d: %s, want %s", x.k, got, x.want)
		}
	}
	for want, x := range map[string][2]string{"1 to 27 December 2026": {"2026-12-01", "2026-12-27"}, "1 October to 31 December 2026": {"2026-10-01", "2026-12-31"},
		"1 December 2026 to 5 January 2027": {"2026-12-01", "2027-01-05"}, "3 May 2026": {"2026-05-03", "2026-05-03"}} {
		if got := longPeriod(x[0], x[1]); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// demoStatements is a hotel with everything that is hard to print: many
// accounts, long names, billions, kobo, a loss, a tax.
func demoStatements(lines int) hotel.Statements {
	part := func(key, name string, n int, each int64) hotel.StatementPart {
		p := hotel.StatementPart{Key: key, Name: name, Lines: []hotel.StatementLine{}}
		for i := 0; i < n; i++ {
			l := hotel.StatementLine{Name: fmt.Sprintf("%s account %d", name, i+1), Kobo: each + int64(i)*37, BeforeKobo: -each / 2}
			if i%4 == 1 {
				l.Name = "Depreciation to Date - Generators, Solar Panels and Batteries of the Annex"
			}
			p.Lines, p.Kobo, p.BeforeKobo = append(p.Lines, l), p.Kobo+l.Kobo, p.BeforeKobo+l.BeforeKobo
		}
		return p
	}
	s := hotel.Statements{From: "2026-01-01", To: "2027-01-01", Upto: "2026-12-31", BeforeFrom: "2025-01-01", BeforeTo: "2026-01-01", State: "open",
		Profit: []hotel.StatementPart{part("income", "Income", 5, 1_234_567_890_12), part("cost", "Cost of sales", 4, 888_888_888_01), part("expense", "Running costs", lines, 334_455_667_89),
			part("other_income", "Other income", 1, 5_000_00), part("other_expense", "Other costs", 2, 7_000_50)},
		Balance: []hotel.StatementPart{part("money", "Cash and bank", 6, 2_000_000_000_10), part("asset", "Owed to the hotel, stock and paid ahead", 5, -300_000_00), part("fixed", "Property and equipment", lines/2, 912_345_678_90),
			part("liability", "To pay within a year", 6, 77_000_000_00), part("loan", "To pay later", 2, 500_000_000_00), part("equity", "Owner's money", 4, 100_000_000_00)},
		Cash:  []hotel.StatementPart{part("running", "Running the hotel", lines, -44_000_000_00), part("investing", "Property and equipment", 0, 0), part("financing", "Owner and loans", 2, 9_000_000_00)},
		Owner: []hotel.StatementLine{{Name: "At the start", Kobo: 1}, {Name: "Profit for the period", Kobo: -5}, {Name: "At the end", Kobo: -4}},
		Notes: []string{strings.Repeat("Something is missing from these figures. ", 6), "Another."}}
	s.BeforeTax, s.IncomeTax, s.NetProfit = hotel.Sum{Kobo: -9_876_543_210_12, BeforeKobo: 4_000_00}, hotel.Sum{Kobo: 1_000_00}, hotel.Sum{Kobo: -9_876_544_210_12}
	s.MoneyInHand, s.Equity = hotel.Sum{Kobo: 12_000_000_000_60}, hotel.Sum{Kobo: -500_000_000_000_00}
	return s
}

// Nothing may run off the page or over its neighbour, however large the
// hotel. HMS_PDF=dir keeps the documents to look at.
func TestStatementsPDFHoldsAnyHotel(t *testing.T) {
	logo := func(d *pdfdoc.Doc) *pdfdoc.Image {
		img := image.NewRGBA(image.Rect(0, 0, 300, 90))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		for y := 20; y < 70; y++ {
			for x := 20; x < 280; x++ {
				img.Set(x, y, color.RGBA{192, 60, 40, 255})
			}
		}
		var b bytes.Buffer
		jpeg.Encode(&b, img, nil)
		return d.AddJPEG(b.Bytes(), 300, 90)
	}
	none := func(*pdfdoc.Doc) *pdfdoc.Image { return nil }
	empty := hotel.Statements{From: "2026-12-01", To: "2027-01-01", Upto: "2026-12-27", BeforeFrom: "2026-11-01", BeforeTo: "2026-12-01", State: "running", Notes: []string{"Nothing has been recorded yet."}}
	for i := 0; i < 5; i++ {
		empty.Profit = append(empty.Profit, hotel.StatementPart{})
	}
	for i := 0; i < 6; i++ {
		empty.Balance = append(empty.Balance, hotel.StatementPart{})
	}
	empty.Cash, empty.Owner = make([]hotel.StatementPart, 3), []hotel.StatementLine{{Name: "At the start"}, {Name: "At the end"}}
	for name, x := range map[string]struct {
		s     hotel.Statements
		logo  func(*pdfdoc.Doc) *pdfdoc.Image
		pages [2]int
	}{"empty": {empty, none, [2]int{5, 5}}, "large": {demoStatements(14), logo, [2]int{6, 9}}, "huge": {demoStatements(110), logo, [2]int{12, 24}}} {
		d := statementsDoc(x.s, hotel.Profile{Contact: hotel.Contact{Address: "1 Road"}}, "The Grand View Hotel, Suites and Conference Centre", "Prepared by the test. Not audited.", x.logo)
		if d.Pages() < x.pages[0] || d.Pages() > x.pages[1] {
			t.Errorf("%s: %d pages", name, d.Pages())
		}
		for i := 0; i < d.Pages(); i++ {
			for _, bad := range d.Page(i).Outside(20) {
				t.Errorf("%s, page %d: %s", name, i+1, bad)
			}
		}
		if dir := os.Getenv("HMS_PDF"); dir != "" {
			os.WriteFile(dir+"/"+name+".pdf", d.Bytes(), 0o644)
		}
	}
}

// A company's statement holds any name, amount and number of lines, and says
// every page's number.
func TestPartyStatementPDFHoldsAnything(t *testing.T) {
	none := func(*pdfdoc.Doc) *pdfdoc.Image { return nil }
	long := hotel.PartyStatement{From: "2026-01-01", To: "2026-12-31", OpeningKobo: -99_999_999_999_99, Party: hotel.Party{Kind: "company", Name: strings.Repeat("International Consolidated Oilfield Services ", 5),
		Address: strings.Repeat("14 Long Street, ", 14), Phone: "0803", Email: strings.Repeat("a", 90) + "@example.com", TaxNo: "123"}}
	bal := long.OpeningKobo
	for i := range 180 {
		k := int64(i-60) * 1_234_567_890_12
		bal += k
		long.Rows = append(long.Rows, hotel.PartyRow{Date: "2026-12-31", Number: "CC-2026-123456", Kind: "charge", Details: strings.Repeat("Ten rooms for the training week, ", i%6), DueDate: "2027-01-30", Kobo: k, BalanceKobo: bal})
	}
	long.ClosingKobo = bal
	for name, x := range map[string]struct {
		s     hotel.PartyStatement
		age   *hotel.PartyAge
		pages [2]int
	}{"nothing": {hotel.PartyStatement{From: "2026-12-01", To: "2026-12-01", Party: hotel.Party{Kind: "supplier", Name: "A"}}, nil, [2]int{1, 1}},
		"long": {long, &hotel.PartyAge{NotDue: 999_999_999_999_99, Days30: 1, Older: 888_888_888_888_88, Unused: 777_777_777_777_77}, [2]int{8, 22}}} {
		d := partyDoc(x.s, x.age, hotel.Profile{Contact: hotel.Contact{Address: "1 Road"}}, "The Grand View Hotel, Suites and Conference Centre", "Prepared by the test", none)
		if d.Pages() < x.pages[0] || d.Pages() > x.pages[1] {
			t.Errorf("%s: %d pages", name, d.Pages())
		}
		for i := 0; i < d.Pages(); i++ {
			for _, bad := range d.Page(i).Outside(20) {
				t.Errorf("%s, page %d: %s", name, i+1, bad)
			}
		}
		if dir := os.Getenv("HMS_PDF"); dir != "" {
			os.WriteFile(dir+"/party-"+name+".pdf", d.Bytes(), 0o644)
		}
	}
}
