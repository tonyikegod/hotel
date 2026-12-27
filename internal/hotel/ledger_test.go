package hotel

import (
	"context"
	"math/rand"
	"strings"
	"testing"
	"time"
)

var (
	accountant = Actor{ID: 21, Name: "Ngozi"}
	owner      = Actor{ID: 22, Name: "Owner"}
)

func postJournal(t *testing.T, h *Hotel, kind, date, memo string, lines ...any) Journal {
	t.Helper()
	j := Journal{Kind: kind, Date: date, Memo: memo}
	for i := 0; i < len(lines); i += 2 {
		j.Lines = append(j.Lines, JournalLine{Key: lines[i].(string), Kobo: int64(lines[i+1].(int))})
	}
	ctx := context.Background()
	saved, err := h.SaveJournal(ctx, j, true, accountant)
	if err != nil {
		t.Fatal(err)
	}
	posted, err := h.PostJournal(ctx, saved.ID, owner)
	if err != nil {
		t.Fatal(err)
	}
	return posted
}

func partOf(list []StatementPart, key string) StatementPart {
	for _, p := range list {
		if p.Key == key {
			return p
		}
	}
	return StatementPart{}
}

func lineOf(p StatementPart, name string) int64 {
	for _, l := range p.Lines {
		if l.Name == name {
			return l.Kobo
		}
	}
	return 0
}

func statementsOK(t *testing.T, h *Hotel, from, to string) Statements {
	t.Helper()
	s, err := h.Statements(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	var open, debit, credit, end int64
	for _, r := range s.Trial {
		open, debit, credit, end = open+r.OpeningKobo, debit+r.DebitKobo, credit+r.CreditKobo, end+r.ClosingKobo
		if r.OpeningKobo+r.DebitKobo-r.CreditKobo != r.ClosingKobo {
			t.Errorf("%s: %d + %d - %d is not %d", r.Name, r.OpeningKobo, r.DebitKobo, r.CreditKobo, r.ClosingKobo)
		}
	}
	if open != 0 || end != 0 || debit != credit {
		t.Errorf("%s to %s: trial balance out: opening %d, debits %d, credits %d, closing %d", from, to, open, debit, credit, end)
	}
	var owner int64
	for _, l := range s.Owner[:len(s.Owner)-1] {
		owner += l.Kobo
	}
	if owner != s.Equity.Kobo {
		t.Errorf("the owner's money adds up to %d, the balance sheet says %d", owner, s.Equity.Kobo)
	}
	cash := s.CashOpening
	for _, p := range s.Cash {
		cash += p.Kobo
	}
	if cash != s.CashClosing {
		t.Errorf("cash flow makes %d, the balance sheet says %d", cash, s.CashClosing)
	}
	return s
}

// December worked out by hand, on paper, line by line. If the code and this
// disagree, the code is wrong.
//
//	1 Dec  Opening: bank 5,000,000; cash 200,000; generator 4,000,000, used up
//	       1,000,000; owes suppliers 700,000; bank loan 2,500,000; capital
//	       4,000,000; earlier profit 1,000,000.
//	2 Dec  Ada: 3 nights at 25,000 = 75,000. Pays 100,000 by transfer.
//	4 Dec  Diesel 60,000 cash.
//	5 Dec  Ada leaves after 25,000 back in cash.
//	10 Dec Bola: 2 nights = 50,000. Pays 20,000 cash. Leaves owing 30,000.
//	12 Dec 80,000 moved from cash to the bank.
//	15 Dec Suppliers paid 300,000 from the bank.
//	20 Dec Owner puts in 500,000. Buys an air conditioner for 450,000.
//	28 Dec Chidi pays 40,000 by POS for two nights from 31 December.
//	31 Dec Salaries 90,000 by transfer. Depreciation 50,000. Loan: 100,000
//	       paid back and 15,000 interest. Chidi's first night, 25,000.
func TestMonthWorkedOutByHand(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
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
	on := func(day int) { c.t = time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC) }
	line := func(ref, kind, method string, kobo int64) {
		t.Helper()
		_, err := h.AddFolioLine(ctx, ref, FolioLine{Kind: kind, Method: method, Description: kind, AmountKobo: kobo}, desk)
		must(err)
	}
	spend := func(date, cat, method string, kobo int64) {
		t.Helper()
		_, err := h.AddExpense(ctx, Expense{Date: date, Category: cat, Method: method, AmountKobo: kobo}, desk)
		must(err)
	}

	postJournal(t, h, "opening", "2026-12-01", "From the old books",
		"transfer", 5_000_000_00, "cash", 200_000_00, "std:generator", 4_000_000_00, "std:dep:power", -1_000_000_00,
		"std:suppliers", -700_000_00, "std:bankloan", -2_500_000_00, "std:capital", -4_000_000_00, keyRetained, -1_000_000_00)
	on(2)
	ada, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-02", CheckOut: "2026-12-05", Guest: guest, CheckInNow: true})
	must(err)
	line(ada.Ref, "payment", "transfer", 100_000_00)
	on(4)
	spend("2026-12-04", "Diesel", "cash", 60_000_00)
	on(5)
	line(ada.Ref, "refund", "cash", 25_000_00)
	_, err = h.CheckOut(ctx, ada.Ref, false)
	must(err)
	on(10)
	bola, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-10", CheckOut: "2026-12-12", Guest: guest, CheckInNow: true})
	must(err)
	line(bola.Ref, "payment", "cash", 20_000_00)
	on(12)
	_, err = h.CheckOut(ctx, bola.Ref, true)
	must(err)
	postJournal(t, h, "transfer", "2026-12-12", "Cash banked", "transfer", 80_000_00, "cash", -80_000_00)
	on(15)
	postJournal(t, h, "general", "2026-12-15", "Paid suppliers", "std:suppliers", 300_000_00, "transfer", -300_000_00)
	on(20)
	postJournal(t, h, "general", "2026-12-20", "Money from the owner", "transfer", 500_000_00, "std:addcapital", -500_000_00)
	postJournal(t, h, "general", "2026-12-20", "Air conditioner", "std:aircon", 450_000_00, "transfer", -450_000_00)
	on(28)
	chidi, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-31", CheckOut: "2027-01-02", Guest: guest})
	must(err)
	line(chidi.Ref, "payment", "pos", 40_000_00)
	on(31)
	spend("2026-12-31", "Salaries", "transfer", 90_000_00)
	postJournal(t, h, "adjusting", "2026-12-31", "Depreciation", "exp:depreciation", 50_000_00, "std:dep:power", -50_000_00)
	postJournal(t, h, "general", "2026-12-31", "Loan repayment", "std:bankloan", 100_000_00, "std:interestout", 15_000_00, "transfer", -115_000_00)

	s := statementsOK(t, h, "2026-12-01", "2027-01-01")
	for what, x := range map[string][2]int64{
		"rooms":             {s.Income.Kobo, 150_000_00},                                              // 75,000 + 50,000 + 25,000
		"running costs":     {partOf(s.Profit, "expense").Kobo, 200_000_00},                           // 60,000 + 90,000 + 50,000
		"operating":         {s.Operating.Kobo, -50_000_00},                                           //
		"loan interest":     {partOf(s.Profit, "other_expense").Kobo, 15_000_00},                      //
		"net profit":        {s.NetProfit.Kobo, -65_000_00},                                           //
		"bank":              {lineOf(partOf(s.Balance, "money"), "Hotel Bank Account"), 4_725_000_00}, // 5,000 + 100 + 80 - 300 + 500 - 450 - 90 - 115 thousand
		"cash":              {lineOf(partOf(s.Balance, "money"), "Cash on Hand"), 55_000_00},          // 200 - 60 - 25 + 20 - 80
		"card money":        {lineOf(partOf(s.Balance, "money"), "POS Card Clearing"), 40_000_00},     //
		"guests owe":        {lineOf(partOf(s.Balance, "asset"), "Guests owe"), 30_000_00},            // Bola
		"guests paid ahead": {lineOf(partOf(s.Balance, "liability"), "Guests paid ahead"), 15_000_00}, // Chidi: 40,000 less one night
		"suppliers":         {lineOf(partOf(s.Balance, "liability"), "Suppliers"), 400_000_00},        //
		"loan":              {partOf(s.Balance, "loan").Kobo, 2_400_000_00},                           //
		"equipment":         {partOf(s.Balance, "fixed").Kobo, 3_400_000_00},                          // 4,000 - 1,000 + 450 - 50
		"assets":            {s.Assets.Kobo, 8_250_000_00},                                            // 4,820 + 30 + 3,400
		"liabilities":       {s.Liabilities.Kobo, 2_815_000_00},                                       //
		"equity":            {s.Equity.Kobo, 5_435_000_00},                                            // 4,000 + 1,000 + 500 - 65
		"equity before":     {s.Equity.BeforeKobo, 5_000_000_00},                                      //
		"cash before":       {s.CashOpening, 5_200_000_00},                                            //
		"cash after":        {s.CashClosing, 4_820_000_00},                                            //
		"from running":      {partOf(s.Cash, "running").Kobo, -330_000_00},                            // 135 from guests - 60 - 90 - 300 - 15
		"from equipment":    {partOf(s.Cash, "investing").Kobo, -450_000_00},                          //
		"from owner, loans": {partOf(s.Cash, "financing").Kobo, 400_000_00},                           // 500 - 100
	} {
		if x[0] != x[1] {
			t.Errorf("%s: %s, by hand %s", what, plainSigned(x[0]), plainSigned(x[1]))
		}
	}

	// The bank account's own page, line by line.
	p, err := h.Ledger(ctx, "transfer", "2026-12-01", "2027-01-01", "", 1, 100)
	must(err)
	if p.OpeningKobo != 5_000_000_00 || p.ClosingKobo != 4_725_000_00 || p.Rows.Total != 7 {
		t.Fatalf("bank page: %d to %d, %d lines", p.OpeningKobo, p.ClosingKobo, p.Rows.Total)
	}
	if last := p.Rows.Items[6]; last.BalanceKobo != 4_725_000_00 {
		t.Errorf("the running balance ends at %d", last.BalanceKobo)
	}
	found, err := h.Ledger(ctx, "transfer", "2026-12-01", "2027-01-01", strings.ToLower(ada.Ref), 1, 100)
	must(err)
	if found.Rows.Total != 1 || found.Rows.Items[0].BalanceKobo != 5_100_000_00 || found.ClosingKobo != 4_725_000_00 {
		t.Errorf("looking for Ada: %+v", found)
	}

	// In January the year is new: December's loss joins the earlier years.
	c.t = time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)
	jan := statementsOK(t, h, "2027-01-01", "2027-02-01")
	eq := partOf(jan.Balance, "equity")
	if got := lineOf(eq, "Profit from Earlier Years"); got != 935_000_00 {
		t.Errorf("earlier years: %d", got)
	}
	if got := lineOf(eq, "Profit this year so far"); got != 25_000_00 {
		t.Errorf("this year: %d", got)
	}
	if jan.NetProfit.BeforeKobo != -65_000_00 || jan.Equity.BeforeKobo != 5_435_000_00 {
		t.Errorf("beside January: %+v %+v", jan.NetProfit, jan.Equity)
	}
}

func plainSigned(k int64) string {
	if k < 0 {
		return "-" + plainKobo(-k)
	}
	return plainKobo(k)
}

func TestJournalRules(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	two := func(a string, x int64, b string, y int64) []JournalLine {
		return []JournalLine{{Key: a, Kobo: x}, {Key: b, Kobo: y}}
	}
	base := Journal{Kind: "general", Date: "2026-12-10", Memo: "Paint", Lines: two("exp:repairs", 5_000_00, "transfer", -5_000_00)}
	for name, x := range map[string]struct {
		change func(*Journal)
		code   string
	}{
		"a kobo out":              {func(j *Journal) { j.Lines = two("exp:repairs", 5_000_01, "transfer", -5_000_00) }, "not_balanced"},
		"one line":                {func(j *Journal) { j.Lines = j.Lines[:1] }, "invalid"},
		"nothing":                 {func(j *Journal) { j.Lines = two("exp:repairs", 0, "transfer", 0) }, "invalid"},
		"no such account":         {func(j *Journal) { j.Lines = two("exp:nothing", 1, "transfer", -1) }, "invalid"},
		"too large":               {func(j *Journal) { j.Lines = two("exp:repairs", maxLineKobo+1, "transfer", -maxLineKobo-1) }, "invalid"},
		"as small as it goes":     {func(j *Journal) { j.Lines = two("exp:repairs", -1<<63, "transfer", -1<<63) }, "invalid"},
		"tomorrow":                {func(j *Journal) { j.Date = "2026-12-13" }, "invalid"},
		"no reason":               {func(j *Journal) { j.Memo = " " }, "invalid"},
		"no such kind":            {func(j *Journal) { j.Kind = "late" }, "invalid"},
		"rent as moved money":     {func(j *Journal) { j.Kind = "transfer"; j.Lines = two("exp:rent", 1, "transfer", -1) }, "invalid"},
		"income as opening money": {func(j *Journal) { j.Kind = "opening"; j.Lines = two("transfer", 1, "std:pool", -1) }, "invalid"},
	} {
		j := base
		x.change(&j)
		if _, err := h.SaveJournal(ctx, j, true, accountant); CodeOf(err) != x.code {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A draft counts for nothing, can be changed, then waits, is sent back,
	// and counts once posted.
	d, err := h.SaveJournal(ctx, base, false, accountant)
	if err != nil || d.Number != "JV-2026-0001" || d.Status != "draft" || d.Lines[0].Account != "Repairs" {
		t.Fatalf("draft: %+v %v", d, err)
	}
	if b := booksOK(t, h, "2026-12-01", "2027-01-01"); b.Entries != 0 {
		t.Fatal("a draft was counted")
	}
	d.Lines = two("exp:repairs", 6_000_00, "transfer", -6_000_00)
	if d, err = h.SaveJournal(ctx, d, true, accountant); err != nil || d.Number != "JV-2026-0001" || d.TotalKobo != 6_000_00 || len(d.Lines) != 2 {
		t.Fatalf("changed: %+v %v", d, err)
	}
	if d, err = h.SendBackJournal(ctx, d.ID, "Which room?", false); err != nil || d.Status != "draft" || d.Note != "Which room?" {
		t.Fatalf("sent back: %+v %v", d, err)
	}
	if _, err = h.SaveLedgerSettings(ctx, LedgerSettings{YearMonth: 1, TwoPeople: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PostJournal(ctx, d.ID, accountant); CodeOf(err) != "not_allowed" {
		t.Fatalf("approved her own: %v", err)
	}
	if d, err = h.PostJournal(ctx, d.ID, owner); err != nil || d.Status != "posted" || d.PostedName != "Owner" {
		t.Fatalf("posted: %+v %v", d, err)
	}
	if b := booksOK(t, h, "2026-12-01", "2027-01-01"); netOf(b, "Repairs") != 6_000_00 || b.ExpensesKobo != 6_000_00 {
		t.Fatalf("after posting: %+v", b.Accounts)
	}

	// Posted is posted, also for the database itself.
	if _, err := h.PostJournal(ctx, d.ID, owner); CodeOf(err) != "bad_state" {
		t.Errorf("posted twice: %v", err)
	}
	if _, err := h.SaveJournal(ctx, d, true, accountant); CodeOf(err) != "bad_state" {
		t.Errorf("changed after posting: %v", err)
	}
	if _, err := h.SendBackJournal(ctx, d.ID, "", true); CodeOf(err) != "bad_state" {
		t.Errorf("discarded after posting: %v", err)
	}
	for _, q := range []string{`UPDATE journal_lines SET kobo = kobo + 1`, `DELETE FROM journal_lines`, `UPDATE journals SET date = '2026-01-01'`, `DELETE FROM journals`} {
		if _, err := h.db.Exec(q); err == nil {
			t.Errorf("the database allowed %s", q)
		}
	}

	// Reversed once, with a reason, by an opposite journal.
	if _, err := h.ReverseJournal(ctx, d.ID, "2026-12-09", "Wrong", owner); CodeOf(err) != "invalid" {
		t.Errorf("reversed before it was written: %v", err)
	}
	back, err := h.ReverseJournal(ctx, d.ID, "", "Wrong room", owner)
	if err != nil || back.ReversalOf != d.ID || back.Date != "2026-12-12" || back.Lines[0].Kobo != -6_000_00 {
		t.Fatalf("reversal: %+v %v", back, err)
	}
	if _, err := h.ReverseJournal(ctx, d.ID, "", "Again", owner); CodeOf(err) != "bad_state" {
		t.Errorf("reversed twice: %v", err)
	}
	if _, err := h.ReverseJournal(ctx, back.ID, "", "Back", owner); CodeOf(err) != "bad_state" {
		t.Errorf("reversed the reversal: %v", err)
	}
	if b := booksOK(t, h, "2026-12-01", "2027-01-01"); netOf(b, "Repairs") != 0 {
		t.Errorf("after the reversal: %+v", b.Accounts)
	}
}

func TestOwnAccounts(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	list, err := h.LedgerAccounts(ctx)
	if err != nil || len(list) < 120 {
		t.Fatalf("%d accounts, %v", len(list), err)
	}
	keys, codes, names := map[string]bool{}, map[string]string{}, map[string]string{}
	for _, a := range list {
		if keys[a.Key] || codes[a.Code] != "" || names[strings.ToLower(a.Name)] != "" || !accTypes[a.Type] || a.Use == "" || !a.Active {
			t.Errorf("%+v clashes with %q or %q, or is incomplete", a, codes[a.Code], names[strings.ToLower(a.Name)])
		}
		if qboTypes[a.Type][0] == "" || iifTypes[a.Type] == "" {
			t.Errorf("QuickBooks has no kind for %s", a.Type)
		}
		keys[a.Key], codes[a.Code], names[strings.ToLower(a.Name)] = true, a.Name, a.Name
	}
	off := false
	find := func(list []LedgerAccount, name string) LedgerAccount {
		for _, a := range list {
			if a.Name == name {
				return a
			}
		}
		return LedgerAccount{}
	}
	list, err = h.ChangeLedgerAccount(ctx, AccountChange{Name: "Rooftop Bar Equipment", Code: "1561", Type: AccFixed})
	mine := find(list, "Rooftop Bar Equipment")
	if err != nil || !mine.Custom || mine.Type != AccFixed || mine.Code != "1561" {
		t.Fatalf("added: %+v %v", mine, err)
	}
	for name, x := range map[string]AccountChange{
		"same name":                {Name: "rooftop bar equipment", Code: "1562", Type: AccFixed},
		"same number":              {Name: "Another", Code: "1561", Type: AccFixed},
		"no number":                {Name: "Another", Type: AccFixed},
		"equipment as cost":        {Key: mine.Key, Name: mine.Name, Type: AccExpense},
		"cash as equipment":        {Key: "cash", Type: AccFixed},
		"cash off":                 {Key: "cash", Active: &off},
		"earlier profit elsewhere": {Key: keyRetained, Type: AccLoan},
	} {
		if _, err := h.ChangeLedgerAccount(ctx, x); CodeOf(err) != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A cost can be filed under cost of sales; its past goes with it.
	if _, err := h.AddExpense(ctx, Expense{Date: "2026-12-12", Category: "food and Drinks", AmountKobo: 9_000_00}, owner); err != nil {
		t.Fatal(err)
	}
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); partOf(s.Profit, "expense").Kobo != 9_000_00 {
		t.Fatalf("%+v", s.Profit)
	}
	if _, err := h.ChangeLedgerAccount(ctx, AccountChange{Key: "exp:food and drinks", Type: AccCost}); err != nil {
		t.Fatal(err)
	}
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); partOf(s.Profit, "cost").Kobo != 9_000_00 || s.Gross.Kobo != -9_000_00 {
		t.Fatalf("%+v", s.Profit)
	}
	// Switched off, an account keeps its past but takes nothing new.
	postJournal(t, h, "general", "2026-12-12", "Rooftop", mine.Key, 5_00, "transfer", -5_00)
	if _, err := h.ChangeLedgerAccount(ctx, AccountChange{Key: mine.Key, Name: mine.Name, Active: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SaveJournal(ctx, Journal{Kind: "general", Date: "2026-12-12", Memo: "x", Lines: []JournalLine{{Key: mine.Key, Kobo: 1}, {Key: "cash", Kobo: -1}}}, true, owner); CodeOf(err) != "invalid" {
		t.Errorf("a switched-off account took a journal: %v", err)
	}
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); partOf(s.Balance, "fixed").Kobo != 5_00 {
		t.Errorf("its past is gone: %+v", s.Balance)
	}
}

func TestOpeningBalances(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 7, Name: "Desk"}
	// Used for a month before the accountant comes: two nights, one each side
	// of the day the books start, nothing paid.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-11-30", CheckOut: "2026-12-02", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}
	c.t = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	if hint, err := h.OpeningHint(ctx, "2026-12-01"); err != nil || hint.GuestsKobo != 25_000_00 {
		t.Fatalf("hint: %+v %v", hint, err)
	}

	f, err := h.ReadOpening(ctx, "\uFEFFGrand View Hotel,,\r\nAccount No,Account,Debit,Credit\r\n1,Hotel Bank Account,\"1,500,000.00\",\r\n2,Guest Accounts,\"25,000\",\r\n"+
		"3,Owner's Capital,,\"₦1,400,000\"\r\n4,Zenith Bank,75000,\r\n5,Room Sales,,(1)\r\n6,Suppliers,,abc\r\n7,owner's capital,,\"200,000\"\r\n,TOTAL,1600000,1600000\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Rows) != 7 || f.Problems != 4 || f.Rows[0].Key != "transfer" || f.Rows[0].Kobo != 1_500_000_00 || f.Rows[2].Kobo != -1_400_000_00 ||
		f.Rows[3].Key != "" || f.Rows[3].Row != 6 {
		t.Fatalf("read: %+v", f)
	}
	for _, bad := range []string{"", "hello", "Account,Debit,Credit\nTotal,5,5\n", "Name,Amount\n"} {
		if _, err := h.ReadOpening(ctx, bad); CodeOf(err) != "invalid" {
			t.Errorf("%q: %v", bad, err)
		}
	}

	first := postJournal(t, h, "opening", "2026-12-01", "Old books", "transfer", 1_500_000_00, "guests", 25_000_00, "std:capital", -1_525_000_00)
	s := statementsOK(t, h, "2026-12-01", "2027-01-01")
	// Only December's night is December's; November's is in the guests' opening balance, once.
	if s.Income.Kobo != 25_000_00 || lineOf(partOf(s.Balance, "asset"), "Guests owe") != 50_000_00 || s.Equity.BeforeKobo != 1_525_000_00 {
		t.Fatalf("%+v", s)
	}
	if fo, _ := h.Folio(ctx, b.Ref); fo.BalanceKobo != 50_000_00 {
		t.Fatalf("the bill: %+v", fo)
	}
	// A quarter that begins before the books do.
	if q := statementsOK(t, h, "2026-10-01", "2027-01-01"); q.Income.Kobo != 25_000_00 || !strings.Contains(strings.Join(q.Notes, " "), "The books start on 1 Dec 2026") {
		t.Fatalf("%+v", q)
	}
	again, err := h.SaveJournal(ctx, Journal{Kind: "opening", Date: "2026-12-01", Memo: "Again", Lines: []JournalLine{{Key: "transfer", Kobo: 1}, {Key: "std:capital", Kobo: -1}}}, true, desk)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.PostJournal(ctx, again.ID, owner); CodeOf(err) != "bad_state" {
		t.Fatalf("two sets of opening balances: %v", err)
	}
	if _, err := h.ReverseJournal(ctx, first.ID, "", "Wrong bank balance", owner); err != nil {
		t.Fatal(err)
	}
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); s.HasOpening || s.Start != "2026-11-30" {
		t.Fatalf("after taking them back: %+v", s)
	}
	if _, err := h.PostJournal(ctx, again.ID, owner); err != nil {
		t.Fatal(err)
	}
	// QuickBooks never gets them.
	if b := booksOK(t, h, "2026-12-01", "2026-12-05"); netOf(b, "Owner's Capital") != 0 {
		t.Error("opening balances are in the journal")
	}
}

func TestClosedMonthStaysAsItWas(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	rooms, _ := h.ListRooms(ctx)
	desk := Actor{ID: 7, Name: "Desk"}
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-11-28", CheckOut: "2026-12-04", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CloseMonth(ctx, "2026-11-28", "2026-12-01", "", owner); CodeOf(err) != "too_early" {
		t.Fatalf("closed before it ended: %v", err)
	}
	c.t = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	x, err := h.Closing(ctx)
	if err != nil || x.From != "2026-11-28" || x.To != "2026-12-01" || !x.CanGo {
		t.Fatalf("%+v %v", x, err)
	}
	draft, _ := h.SaveJournal(ctx, Journal{Kind: "general", Date: "2026-11-30", Memo: "x", Lines: []JournalLine{{Key: "exp:rent", Kobo: 1}, {Key: "cash", Kobo: -1}}}, false, desk)
	if _, err := h.CloseMonth(ctx, x.From, x.To, "", owner); CodeOf(err) != "bad_state" {
		t.Fatalf("closed over a draft: %v", err)
	}
	if _, err := h.SendBackJournal(ctx, draft.ID, "", true); err != nil {
		t.Fatal(err)
	}
	nov, err := h.CloseMonth(ctx, x.From, x.To, "Checked", owner)
	if err != nil || nov.ProfitKobo != 75_000_00 { // 28, 29, 30 November
		t.Fatalf("%+v %v", nov, err)
	}

	// Nothing can be dated in it.
	if _, err := h.AddExpense(ctx, Expense{Date: "2026-11-30", Category: "Diesel", AmountKobo: 1_00}, desk); CodeOf(err) != "day_closed" {
		t.Errorf("an expense got in: %v", err)
	}
	if _, err := h.SaveJournal(ctx, Journal{Kind: "general", Date: "2026-11-30", Memo: "x", Lines: []JournalLine{{Key: "exp:rent", Kobo: 1}, {Key: "cash", Kobo: -1}}}, true, desk); CodeOf(err) != "day_closed" {
		t.Errorf("a journal got in: %v", err)
	}

	// The desk still works: the stay's price is changed, which changes
	// November's nights. November stays as it was closed.
	if _, err := h.db.Exec(`UPDATE bookings SET total_kobo = 12000000 WHERE ref = ?`, b.Ref); err != nil {
		t.Fatal(err)
	}
	s := statementsOK(t, h, "2026-11-01", "2026-12-01")
	if s.State != "closed" || s.Income.Kobo != 75_000_00 || !strings.Contains(strings.Join(s.Notes, " "), "as they were closed") {
		t.Fatalf("November moved: %+v", s)
	}
	x, err = h.Closing(ctx)
	if err != nil || len(x.Late) != 2 || len(x.LateFor) != 3 {
		t.Fatalf("late: %+v %v", x, err)
	}
	late, err := h.BringLateChanges(ctx, owner)
	if err != nil || late.TotalKobo != 15_000_00 || late.Date != "2026-12-02" {
		t.Fatalf("brought in: %+v %v", late, err)
	}
	if _, err := h.BringLateChanges(ctx, owner); CodeOf(err) != "bad_state" {
		t.Errorf("brought in twice: %v", err)
	}
	// Both months together now say what the bill says: 5 nights so far of a
	// ₦120,000 stay of 6.
	if s := statementsOK(t, h, "2026-11-01", "2027-01-01"); s.Income.Kobo != 100_000_00 {
		t.Errorf("together: %d", s.Income.Kobo)
	}
	if fo, _ := h.Folio(ctx, b.Ref); fo.BalanceKobo != 120_000_00 {
		t.Errorf("the bill: %+v", fo)
	}

	// Reopening would count the change twice, so the journal goes first.
	if _, err := h.ReopenMonth(ctx, nov.ID, "Missed a receipt", owner); CodeOf(err) != "bad_state" {
		t.Fatalf("reopened: %v", err)
	}
	if _, err := h.ReverseJournal(ctx, late.ID, "", "Reopening", owner); err != nil {
		t.Fatal(err)
	}
	if r, err := h.ReopenMonth(ctx, nov.ID, "Missed a receipt", owner); err != nil || !r.Reopened || r.ReopenedName != "Owner" {
		t.Fatalf("%+v %v", r, err)
	}
	if s := statementsOK(t, h, "2026-11-01", "2026-12-01"); s.State != "open" || s.Income.Kobo != 60_000_00 {
		t.Errorf("reopened November: %+v", s)
	}
}

// Whatever happened, in whatever order, with months closed or not, the
// statements add up, closing changes no figure, and a copy on the VPS says
// the same.
func TestStatementsWhateverHappens(t *testing.T) {
	for seedNo := int64(1); seedNo <= 4; seedNo++ {
		ctx := context.Background()
		h, c := randomMonth(t, seedNo)
		r := rand.New(rand.NewSource(seedNo))
		keys := []string{"cash", "transfer", "std:safe", "exp:rent", "std:generator", "std:bankloan", "std:capital", "std:suppliers", "guests", "std:pool", "exp:bank charges", "std:drawings"}
		for i := 0; i < 25; i++ {
			j := Journal{Kind: "general", Date: addDays("2026-11-01", r.Intn(30)), Memo: "Random"}
			var sum int64
			for n := 1 + r.Intn(4); n > 0; n-- {
				v := r.Int63n(9_999_999) - 5_000_000
				if v == 0 {
					v = 1
				}
				sum += v
				j.Lines = append(j.Lines, JournalLine{Key: keys[r.Intn(len(keys))], Kobo: v})
			}
			if sum == 0 {
				continue
			}
			j.Lines = append(j.Lines, JournalLine{Key: keys[r.Intn(len(keys))], Kobo: -sum})
			saved, err := h.SaveJournal(ctx, j, true, accountant)
			if err != nil {
				t.Fatal(err)
			}
			if r.Intn(5) > 0 {
				if _, err := h.PostJournal(ctx, saved.ID, owner); err != nil {
					t.Fatal(err)
				}
				if r.Intn(4) == 0 {
					if _, err := h.ReverseJournal(ctx, saved.ID, "", "Random", owner); err != nil {
						t.Fatal(err)
					}
				}
			} else if _, err := h.SendBackJournal(ctx, saved.ID, "", true); err != nil {
				t.Fatal(err)
			}
		}
		booksOK(t, h, "2026-11-01", "2026-12-01")
		c.t = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
		before := statementsOK(t, h, "2026-11-01", "2026-12-01")
		for i := 0; i < 5; i++ { // any stretch of days
			a := addDays("2026-11-01", r.Intn(25))
			statementsOK(t, h, a, addDays(a, 1+r.Intn(20)))
		}
		// Every account's own page ends where the trial balance does.
		for _, row := range before.Trial {
			p, err := h.Ledger(ctx, row.Key, "2026-11-01", "2026-12-01", "", 1, 10)
			if err != nil || p.OpeningKobo != row.OpeningKobo || p.ClosingKobo != row.ClosingKobo || p.DebitKobo != row.DebitKobo {
				t.Errorf("%s: %+v, trial balance %+v, %v", row.Name, p, row, err)
			}
		}

		x, err := h.Closing(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range x.Checks {
			if k.Name == "Cash shifts" && k.State == "stop" {
				list, _ := idsOfDB(h, `SELECT id FROM shifts WHERE closed_at = ''`)
				for _, id := range list {
					if _, err := h.CloseShift(ctx, id, ShiftClose{Note: "end"}, owner); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if _, err := h.CloseMonth(ctx, x.From, x.To, "", owner); err != nil {
			t.Fatal(err)
		}
		after := statementsOK(t, h, "2026-11-01", "2026-12-01")
		if after.NetProfit != before.NetProfit || after.Assets != before.Assets || after.CashClosing != before.CashClosing {
			t.Errorf("closing changed the figures: %+v, %+v", before, after)
		}
		if x, _ := h.Closing(ctx); len(x.Late) != 0 {
			t.Errorf("changes right after closing: %+v", x.Late)
		}

		dec := statementsOK(t, h, "2026-12-01", "2027-01-01")
		copyOf := newTestHotel(t, c)
		var seq int64
		for {
			list, err := h.ChangesAfter(ctx, seq, 500)
			if err != nil {
				t.Fatal(err)
			}
			if len(list) == 0 {
				break
			}
			for range 2 { // the same batch twice is safe
				if seq, err = copyOf.ApplyChanges(ctx, list); err != nil {
					t.Fatal(err)
				}
			}
		}
		theirs := statementsOK(t, copyOf, "2026-12-01", "2027-01-01")
		if theirs.Assets != dec.Assets || theirs.NetProfit != dec.NetProfit || theirs.Start != dec.Start || len(theirs.Trial) != len(dec.Trial) {
			t.Errorf("the copy differs: %+v, %+v", dec, theirs)
		}
	}
}

func idsOfDB(h *Hotel, query string) ([]int64, error) {
	rows, err := h.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
