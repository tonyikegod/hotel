package hotel

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func creditHotel(t *testing.T) (*Hotel, *clock, RoomType) {
	c := &clock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	return h, c, seed(t, h, "101", "102", "103")
}

func party(t *testing.T, h *Hotel, p Party) Party {
	t.Helper()
	p, err := h.SaveParty(context.Background(), p, true)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func addDoc(t *testing.T, h *Hotel, d NewPartyDoc) PartyDoc {
	t.Helper()
	d.Approve = true
	got, err := h.AddPartyDoc(context.Background(), d, true, owner)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "approved" {
		t.Fatalf("%+v", got)
	}
	return got
}

func closingOf(s Statements, key string) int64 {
	for _, r := range s.Trial {
		if r.Key == key {
			return r.ClosingKobo
		}
	}
	return 0
}

// agesOK checks that the ageing report adds up and agrees with the books.
func agesOK(t *testing.T, h *Hotel, kind, asOf string) PartyAges {
	t.Helper()
	r, err := h.PartyAges(context.Background(), kind, asOf)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range append(slices.Clone(r.Rows), r.Total) {
		if x.NotDue+x.Days30+x.Days60+x.Days90+x.Older+x.Disputed-x.Unused != x.Total {
			t.Errorf("%s %s: %+v doesn't add up", asOf, x.Name, x)
		}
	}
	if want := agesByHand(t, h, kind, asOf); !slices.Equal(r.Rows, want) {
		t.Errorf("%s:\ngot  %+v\nwant %+v", asOf, r.Rows, want)
	}
	for _, c := range r.Checks {
		if !c.OK {
			t.Errorf("%s %s: accounts say %d, the books %d", asOf, c.Name, c.PartyKobo, c.BooksKobo)
		}
	}
	return r
}

// agesByHand is the same report the plain way: one record after another.
func agesByHand(t *testing.T, h *Hotel, kind, asOf string) []PartyAge {
	t.Helper()
	type doc struct {
		party          int64
		kind, due, why string
		open           int64
	}
	docs := map[int64]*doc{}
	rows, err := h.db.Query(`SELECT id, party_id, kind, due_date, disputed, kobo FROM party_docs WHERE status = 'approved' AND date <= ?`, asOf)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var id int64
		var d doc
		must(t, rows.Scan(&id, &d.party, &d.kind, &d.due, &d.why, &d.open))
		docs[id] = &d
	}
	rows, err = h.db.Query(`SELECT from_doc, to_doc, kobo FROM party_allocs WHERE undone = 0`)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var from, to, kobo int64
		must(t, rows.Scan(&from, &to, &kobo))
		if docs[from] != nil && docs[to] != nil {
			docs[from].open -= kobo
			docs[to].open -= kobo
		}
	}
	out := []PartyAge{}
	rows, err = h.db.Query(`SELECT id, name, control FROM ledger_parties WHERE kind = ? ORDER BY lower(name), id`, kind)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var a PartyAge
		must(t, rows.Scan(&a.ID, &a.Name, &a.Control))
		any := false
		for _, d := range docs {
			if d.party != a.ID || d.open == 0 {
				continue
			}
			any = true
			late := 0
			if d.due != "" {
				late = daysBetween(d.due, asOf)
			}
			a.Total += d.open
			switch {
			case d.kind != "charge" && d.kind != "bill" && d.kind != "opening":
				a.Unused += d.open
				a.Total -= 2 * d.open
			case d.why != "":
				a.Disputed += d.open
			case late > 90:
				a.Older += d.open
			case late > 60:
				a.Days90 += d.open
			case late > 30:
				a.Days60 += d.open
			case late > 0:
				a.Days30 += d.open
			default:
				a.NotDue += d.open
			}
		}
		if any {
			out = append(out, a)
		}
	}
	return out
}

// A company's stay from check-in to payment, worked out by hand: two nights
// in a room and laundry of ₦6,000; the guest pays ₦6,000, the company the
// rest, keeping back ₦2,500 of tax.
func TestCompanyAccountWorkedOutByHand(t *testing.T) {
	ctx := context.Background()
	h, c, rt := creditHotel(t)
	b := walkIn(t, h, "101", "Ada Obi", "2026-12-03", 0)
	if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 6_000_00}, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddFolioLine(ctx, b.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 6_000_00}, owner); err != nil {
		t.Fatal(err)
	}
	room := b.TotalKobo
	acme := party(t, h, Party{Kind: "company", Name: "Acme Ltd", TermsDays: 14, LimitKobo: room})

	if _, _, err := h.ChargeCompany(ctx, b.Ref, acme.ID, room+1, "", "", "", false, owner); CodeOf(err) != "too_much" {
		t.Fatalf("more than the guest owes: %v", err)
	}
	if _, err := h.CheckOut(ctx, b.Ref, false); CodeOf(err) != "balance_due" {
		t.Fatalf("left owing: %v", err)
	}
	f, d, err := h.ChargeCompany(ctx, b.Ref, acme.ID, room, "", "LPO 77", "tap", false, owner)
	if err != nil || f.BalanceKobo != 0 || f.CompanyKobo != room || f.PaymentsKobo != 6_000_00 || len(f.Companies) != 1 || d.DueDate != "2026-12-15" {
		t.Fatalf("%v %+v %+v", err, f, d)
	}
	if again, _, err := h.ChargeCompany(ctx, b.Ref, acme.ID, room, "", "LPO 77", "tap", false, owner); err != nil || again.CompanyKobo != room {
		t.Fatalf("the same tap: %v %+v", err, again)
	}
	c.advance(48 * time.Hour)
	s := statementsOK(t, h, "2026-12-01", "2026-12-04")
	if a, l := partOf(s.Balance, "asset"), partOf(s.Balance, "liability"); lineOf(a, "Guests owe") != 0 || lineOf(l, "Guests paid ahead") != 0 || lineOf(a, "Companies Owing") != room {
		t.Errorf("the debt didn't move from the guest to the company: %+v %+v", a, l)
	}
	if _, err := h.CheckOut(ctx, b.Ref, false); err != nil {
		t.Fatal(err)
	}
	if owing, sum, err := h.MoneyOwed(ctx); err != nil || len(owing) != 0 || sum != 0 {
		t.Errorf("the guest is still on the list of debts: %v %+v", err, owing)
	}
	got := addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: acme.ID, Kind: "receipt", Date: "2026-12-03", Kobo: room, HeldKobo: 2_500_00, Account: "transfer", TheirRef: "TRF 9"},
		Settle: []PartySettle{{To: d.ID, Kobo: room}}})
	s = statementsOK(t, h, "2026-12-01", "2027-01-01")
	for key, want := range map[string]int64{"std:corporate": 0, "guests": 0, "transfer": room - 2_500_00, "std:whtcredit": 2_500_00, "cash": 6_000_00,
		"rooms:" + fmt.Sprint(rt.ID): -room, "charges": -6_000_00} {
		if v := closingOf(s, key); v != want {
			t.Errorf("%s is %d, not %d", key, v, want)
		}
	}
	if s.Income.Kobo != room+6_000_00 {
		t.Errorf("income %d: a company's bill or its payment was counted as income", s.Income.Kobo)
	}
	booksOK(t, h, "2026-12-01", "2027-01-01")
	if r := agesOK(t, h, "company", "2026-12-02"); r.Total.Total != room || r.Total.NotDue != room {
		t.Errorf("a day before the payment: %+v", r.Total)
	}
	if r := agesOK(t, h, "company", "2026-12-03"); len(r.Rows) != 0 {
		t.Errorf("after it: %+v", r.Rows)
	}
	rep, err := h.Report(ctx, "2026-12-01", "2026-12-04")
	if err != nil || rep.Payments["transfer"] != room-2_500_00 || rep.Payments["cash"] != 6_000_00 {
		t.Errorf("money received: %v %v", rep.Payments, err)
	}
	st, err := h.PartyStatement(ctx, acme.ID, "2026-12-01", "2026-12-31")
	if err != nil || len(st.Rows) != 2 || st.Rows[0].BalanceKobo != room || st.ClosingKobo != 0 {
		t.Errorf("%v %+v", err, st)
	}

	// Taking the company's bill back while a payment settles it would leave
	// the payment settling nothing.
	if _, err := h.EndPartyDoc(ctx, d.ID, "wrong company", owner); CodeOf(err) != "bad_state" {
		t.Fatalf("undone under a payment: %v", err)
	}
	if _, err := h.EndPartyDoc(ctx, got.ID, "bounced", owner); err != nil {
		t.Fatal(err)
	}
	if a, _ := h.PartyAccount(ctx, acme.ID); a.BalanceKobo != room || len(a.Open) != 1 || a.Open[0].SettledKobo != 0 {
		t.Fatalf("after the payment bounced: %+v", a)
	}
	if _, err := h.EndPartyDoc(ctx, d.ID, "wrong company", owner); err != nil {
		t.Fatal(err)
	}
	if f, _ := h.Folio(ctx, b.Ref); f.BalanceKobo != room {
		t.Fatalf("the guest owes %d again, want %d", f.BalanceKobo, room)
	}
	statementsOK(t, h, "2026-12-01", "2027-01-01")
	agesOK(t, h, "company", "2026-12-03")
}

// Many desks charge the same company at once: it never owes more than its
// limit, and no bill is charged for more than the guest owes.
func TestCompanyLimitHoldsUnderPressure(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	a, b := walkIn(t, h, "101", "Ada Obi", "2026-12-03", 0), walkIn(t, h, "102", "Bode Ige", "2026-12-03", 0)
	acme := party(t, h, Party{Kind: "company", Name: "Acme", LimitKobo: 45_000_00})
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ref := a.Ref
			if i%2 == 1 {
				ref = b.Ref
			}
			_, _, err := h.ChargeCompany(ctx, ref, acme.ID, 10_000_00, "", "", "", false, owner)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				won++
			} else if CodeOf(err) != "over_limit" {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if p, _ := h.party(h.db, acme.ID); won != 4 || p.BalanceKobo != 40_000_00 {
		t.Fatalf("%d charged, the company owes %d", won, p.BalanceKobo)
	}
	// Past the limit only with leave and a reason.
	if _, _, err := h.ChargeCompany(ctx, a.Ref, acme.ID, 10_000_00, "", "", "", true, owner); err == nil {
		t.Error("over the limit without a reason")
	}
	if _, _, err := h.ChargeCompany(ctx, a.Ref, acme.ID, 10_000_00, "The MD called", "", "", true, owner); err != nil {
		t.Error(err)
	}
	// Who may not decide limits can't set one.
	p := acme
	p.LimitKobo = 1_000_000_00
	if _, err := h.SaveParty(ctx, p, false); CodeOf(err) != "not_allowed" {
		t.Errorf("limit raised by anyone: %v", err)
	}
	if n, err := h.SaveParty(ctx, Party{Kind: "company", Name: "New", LimitKobo: 5_000_00}, false); err != nil || n.LimitKobo != 0 {
		t.Errorf("a new company with a limit by anyone: %v %+v", err, n)
	}
	h.db.Exec(`UPDATE bookings SET status = 'confirmed' WHERE ref = ?`, b.Ref)
	if _, _, err := h.ChargeCompany(ctx, b.Ref, acme.ID, 1_00, "x", "", "", true, owner); CodeOf(err) != "bad_state" {
		t.Errorf("a guest who never came: %v", err)
	}
}

// Buying on credit: the cost counts on the bill's day in the books, Expenses
// and Profit alike, and paying it later costs nothing more.
func TestSupplierBillsCountOnce(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot", TermsDays: 7})
	bill := addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 100_000_00, Account: "exp:food and drinks", TheirRef: "INV-1"}})
	gen := addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 900_000_00, Account: "std:generator", TheirRef: "INV-2"}})
	for _, ref := range []string{"INV-1", "inv-1"} {
		if _, err := h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 5_00, Account: "exp:diesel", TheirRef: ref}}, true, owner); CodeOf(err) != "already_there" {
			t.Errorf("%s twice: %v", ref, err)
		}
	}
	c.advance(10 * 24 * time.Hour)
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "credit", Date: "2026-12-05", Kobo: 10_000_00, Account: "exp:food and drinks", Memo: "Broken bottles"},
		Settle: []PartySettle{{To: bill.ID, Kobo: 10_000_00}}})
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "payment", Date: "2026-12-10", Kobo: 500_000_00, HeldKobo: 20_000_00, Account: "transfer"},
		Settle: []PartySettle{{To: bill.ID, Kobo: 90_000_00}, {To: gen.ID, Kobo: 400_000_00}}})
	s := statementsOK(t, h, "2026-12-01", "2027-01-01")
	for key, want := range map[string]int64{"std:suppliers": -490_000_00, "exp:food and drinks": 90_000_00, "std:generator": 900_000_00, "transfer": -480_000_00, "std:wht": -20_000_00} {
		if v := closingOf(s, key); v != want {
			t.Errorf("%s is %d, not %d", key, v, want)
		}
	}
	booksOK(t, h, "2026-12-01", "2027-01-01")
	p, err := h.Profit(ctx, "2026-12-01", "2027-01-01")
	if err != nil || p.ExpensesKobo != 90_000_00 || p.Months[11].ExpensesKobo != 90_000_00 {
		t.Errorf("Profit counts %d: %v", p.ExpensesKobo, err)
	}
	r := agesOK(t, h, "supplier", "2026-12-11")
	if r.Total.Total != 490_000_00 || r.Total.Days30 != 500_000_00 || r.Total.Unused != 10_000_00 {
		t.Errorf("%+v", r.Total)
	}
	list, _ := h.ListExpenses(ctx, "2026-12-01", "2027-01-01", 0)
	if len(list) != 1 || list[0].Method != paidLater {
		t.Fatalf("%+v", list)
	}
	if _, err := h.VoidExpense(ctx, list[0].ID, "x"); CodeOf(err) != "bad_state" {
		t.Errorf("the expense was voided under the supplier's bill: %v", err)
	}
	for _, bad := range []string{"", "guests", "cash", "std:corporate", "std:dep:other", "rooms:1", "std:capital", "nothing"} {
		if _, err := h.AddPartyDoc(ctx, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 5_00, Account: bad}}, true, owner); err == nil {
			t.Errorf("a bill for %q", bad)
		}
	}
}

// The person who writes it isn't the one who approves it, when the hotel says
// so; nothing counts before that; and what is approved can't be changed.
func TestPartyApproval(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	if _, err := h.SaveLedgerSettings(ctx, LedgerSettings{YearMonth: 1, TwoPeople: true}); err != nil {
		t.Fatal(err)
	}
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	bill := NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 80_000_00, Account: "exp:diesel", TheirRef: "7"}, Approve: true}
	if _, err := h.AddPartyDoc(ctx, bill, true, accountant); CodeOf(err) != "not_allowed" {
		t.Fatalf("approved by its writer: %v", err)
	}
	bill.Approve = false
	d, err := h.AddPartyDoc(ctx, bill, true, accountant)
	if err != nil || d.Status != "waiting" {
		t.Fatal(d, err)
	}
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); closingOf(s, "std:suppliers") != 0 {
		t.Error("it counts before it is approved")
	}
	if _, err := h.ApprovePartyDoc(ctx, d.ID, accountant); CodeOf(err) != "not_allowed" {
		t.Errorf("%v", err)
	}
	if d, err = h.ApprovePartyDoc(ctx, d.ID, owner); err != nil || d.ApprovedName != owner.Name {
		t.Fatal(d, err)
	}
	if _, err := h.ApprovePartyDoc(ctx, d.ID, owner); CodeOf(err) != "bad_state" {
		t.Errorf("twice: %v", err)
	}
	for _, q := range []string{`UPDATE party_docs SET kobo = 1 WHERE id = ?`, `UPDATE party_docs SET status = 'waiting' WHERE id = ?`, `DELETE FROM party_docs WHERE id = ?`} {
		if _, err := h.db.Exec(q, d.ID); err == nil {
			t.Errorf("the database allowed %s", q)
		}
	}

	// A refused record holds nothing and its number may be used again.
	pay := NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "payment", Date: "2026-12-01", Kobo: 80_000_00, Account: "cash"}, Settle: []PartySettle{{To: d.ID, Kobo: 80_000_00}}}
	p1, err := h.AddPartyDoc(ctx, pay, false, accountant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddPartyDoc(ctx, pay, false, accountant); CodeOf(err) != "too_much" {
		t.Errorf("the same bill paid twice while the first waits: %v", err)
	}
	c.advance(31 * 24 * time.Hour)
	x, err := h.Closing(ctx)
	if err != nil || x.CanGo {
		t.Errorf("December could close over a waiting payment: %v %+v", err, x.Checks)
	}
	if _, err := h.EndPartyDoc(ctx, p1.ID, "wrong account", owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CloseMonth(ctx, "2026-12-01", "2027-01-01", "", owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddPartyDoc(ctx, pay, false, accountant); CodeOf(err) != "day_closed" {
		t.Errorf("dated in a closed month: %v", err)
	}
	if _, err := h.EndPartyDoc(ctx, d.ID, "x", owner); CodeOf(err) != "day_closed" {
		t.Errorf("undone in a closed month: %v", err)
	}
}

// Days late at each edge, over a leap day, with a dispute, a part payment and
// money not yet put against anything.
func TestAgeingEdges(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2028, 3, 31, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	acme := party(t, h, Party{Kind: "company", Name: "Acme", LimitKobo: 1})
	open := func(due string, kobo int64) PartyDoc {
		return addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: acme.ID, Kind: "opening", Date: "2027-01-01", DueDate: due, Kobo: kobo, Memo: "Old books"}})
	}
	open("2028-02-29", 1_00) // on a leap day: 1 day late on 1 March, 31 on 31 March
	open("2028-03-01", 10_00)
	open("2028-03-31", 100_00)
	open("2028-01-01", 1_000_00) // 90 days
	open("2027-12-31", 10_000_00)
	d := open("2027-06-01", 100_000_00)
	if _, err := h.DisputePartyDoc(ctx, d.ID, "They say they never stayed"); err != nil {
		t.Fatal(err)
	}
	r, err := h.PartyAges(ctx, "company", "2028-03-31")
	want := PartyAge{Name: "", NotDue: 100_00, Days30: 10_00, Days60: 1_00, Days90: 1_000_00, Older: 10_000_00, Disputed: 100_000_00, Total: 111_111_00}
	if err != nil || r.Total != want {
		t.Fatalf("%v\n%+v\n%+v", err, r.Total, want)
	}
	if r, _ := h.PartyAges(ctx, "company", "2028-03-01"); r.Total.Days30 != 1_00 || r.Total.NotDue != 110_00 {
		t.Errorf("on 1 March: %+v", r.Total)
	}
	// The opening balances were never entered, so the report says the books
	// don't know of these debts.
	if len(r.Checks) != 1 || r.Checks[0].OK || r.Checks[0].BooksKobo != 0 {
		t.Errorf("%+v", r.Checks)
	}
	postJournal(t, h, "opening", "2027-01-01", "Old books", "std:corporate", 111_111_00, "std:capital", -111_111_00)
	agesOK(t, h, "company", "2028-03-31")

	w := NewPartyDoc{PartyDoc: PartyDoc{PartyID: acme.ID, Kind: "writeoff", Date: "2028-03-31", Kobo: 100_000_00, Memo: "Agreed with the owner"}}
	if _, err := h.AddPartyDoc(ctx, w, true, owner); err == nil {
		t.Error("written off without saying which bill")
	}
	w.Settle = []PartySettle{{To: d.ID, Kobo: 60_000_00}}
	if _, err := h.AddPartyDoc(ctx, w, true, owner); err == nil {
		t.Error("written off more than the bill it closes")
	}
	w.Settle[0].Kobo = 100_000_00
	addDoc(t, h, w)
	if r := agesOK(t, h, "company", "2028-03-31"); r.Total.Disputed != 0 || r.Total.Total != 11_111_00 {
		t.Errorf("%+v", r.Total)
	}
	booksOK(t, h, "2028-03-01", "2028-04-01")
	if ex, _ := h.Expenses(ctx, "2028-03-01", "2028-04-01"); ex.TotalKobo != 100_000_00 {
		t.Errorf("bad debts in Expenses: %+v", ex)
	}
}

// Sixty random things on random accounts in a random month: the accounts
// always add up to the books, on every day; closing the month changes
// nothing; the VPS copy and a restored PC say the same.
func TestAccountsAgreeWithTheBooksWhateverHappens(t *testing.T) {
	for seedNo := int64(1); seedNo <= 4; seedNo++ {
		ctx := context.Background()
		h, c := randomMonth(t, seedNo)
		r := rand.New(rand.NewSource(seedNo))
		var all []Party
		for i, name := range []string{"Acme", "State House", "Wakanow", "Depot", "Diesel Man"} {
			p := Party{Kind: "company", Name: name, LimitKobo: 50_000_000_00, TermsDays: r.Intn(20), Control: []string{"std:corporate", "std:government", "std:agents", "", ""}[i]}
			if i > 2 {
				p.Kind = "supplier"
			}
			all = append(all, party(t, h, p))
		}
		did, refused := map[string]int{}, map[string]int{}
		for range 60 {
			p := all[r.Intn(len(all))]
			a, err := h.PartyAccount(ctx, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			kobo := 1 + r.Int63n(90_000_00)
			d := NewPartyDoc{PartyDoc: PartyDoc{PartyID: p.ID, Date: addDays("2026-11-01", r.Intn(30)), Kobo: kobo, Memo: "Random"}, Approve: r.Intn(4) > 0}
			var act string
			if p.Kind == "company" {
				act = []string{"charge", "charge", "charge", "receipt", "receipt", "credit", "writeoff", "undo", "settle"}[r.Intn(9)]
			} else {
				act = []string{"bill", "bill", "bill", "payment", "payment", "credit", "undo", "settle"}[r.Intn(8)]
				d.Account = []string{"exp:diesel", "exp:food and drinks", "std:aircon", "std:foodused"}[r.Intn(4)]
			}
			switch act {
			case "charge":
				bills, err := h.OpenBills(ctx, "", true, 1, 50)
				if err != nil {
					t.Fatal(err)
				}
				if len(bills.Bills) == 0 {
					continue
				}
				b := bills.Bills[r.Intn(len(bills.Bills))]
				_, _, err = h.ChargeCompany(ctx, b.Ref, p.ID, 1+r.Int63n(b.BalanceKobo), "", "", "", false, owner)
				note(did, refused, act, err)
				continue
			case "undo":
				list, err := h.PartyDocs(ctx, p.ID, 1, 50)
				if err != nil {
					t.Fatal(err)
				}
				if len(list.Items) > 0 {
					_, err = h.EndPartyDoc(ctx, list.Items[r.Intn(len(list.Items))].ID, "Random", owner)
					note(did, refused, act, err)
				}
				continue
			case "settle":
				if len(a.Open) > 0 && len(a.Unused) > 0 {
					from, to := a.Unused[0], a.Open[r.Intn(len(a.Open))]
					_, err := h.SettleParty(ctx, from.ID, []PartySettle{{To: to.ID, Kobo: 1 + r.Int63n(to.Kobo)}}, owner)
					note(did, refused, act, err)
				}
				continue
			case "receipt", "payment":
				d.Account = []string{"cash", "transfer", "std:bank2", "pos"}[r.Intn(4)]
				if r.Intn(3) == 0 {
					d.HeldKobo = kobo / 10
				}
			case "writeoff":
				if len(a.Open) == 0 {
					continue
				}
				d.Kobo = a.Open[0].Kobo - a.Open[0].SettledKobo
				d.Settle = []PartySettle{{To: a.Open[0].ID, Kobo: d.Kobo}}
			}
			d.Kind = act
			_, err = h.AddPartyDoc(ctx, d, true, owner)
			note(did, refused, act, err)
		}
		for _, k := range []string{"charge", "receipt", "bill", "payment", "credit"} {
			if did[k] == 0 {
				t.Errorf("seed %d never did %s: %v, refused %v", seedNo, k, did, refused)
			}
		}
		if waiting, _ := h.PartyDocs(ctx, 0, 1, 100); len(waiting.Items) > 0 {
			for _, d := range waiting.Items {
				if _, err := h.ApprovePartyDoc(ctx, d.ID, owner); err != nil {
					t.Fatal(err)
				}
			}
		}
		booksOK(t, h, "2026-11-01", "2026-12-01")
		// Adding up alike records in the database gives the same kobo for each
		// day, account and guest as reading every record.
		sums := func(list []JournalEntry, err error) map[string]int64 {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			m := map[string]int64{}
			for _, e := range list {
				for _, l := range e.Lines {
					if k := e.Date + " " + e.Kind + " " + l.Key + " " + l.guest; m[k]+l.Kobo == 0 {
						delete(m, k)
					} else {
						m[k] += l.Kobo
					}
				}
			}
			return m
		}
		one, many := sums(h.partyTotals(h.db, nil, "2026-11-01", "2026-12-01", "", "")), sums(h.partyEntries(h.db, nil, "2026-11-01", "2026-12-01", "", ""))
		if len(many) < 10 || !maps.Equal(one, many) {
			t.Errorf("seed %d: added up %v, one by one %v", seedNo, one, many)
		}
		before := statementsOK(t, h, "2026-11-01", "2026-12-01")
		for i := 0; i < 30; i += 7 {
			for _, k := range []string{"company", "supplier"} {
				agesOK(t, h, k, addDays("2026-11-01", i))
			}
		}
		// Each guest's bill still agrees with the lists of bills.
		if bills, err := h.OpenBills(ctx, "", false, 1, 100); err != nil {
			t.Fatal(err)
		} else {
			for _, b := range bills.Bills {
				if f, _ := h.Folio(ctx, b.Ref); f.BalanceKobo != b.BalanceKobo {
					t.Errorf("%s owes %d on the bill and %d in the list", b.Ref, f.BalanceKobo, b.BalanceKobo)
				}
			}
		}

		c.t = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
		list, _ := idsOfDB(h, `SELECT id FROM shifts WHERE closed_at = ''`)
		for _, id := range list {
			if _, err := h.CloseShift(ctx, id, ShiftClose{Note: "end"}, owner); err != nil {
				t.Fatal(err)
			}
		}
		x, err := h.Closing(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.CloseMonth(ctx, x.From, x.To, "", owner); err != nil {
			t.Fatal(err)
		}
		if after := statementsOK(t, h, "2026-11-01", "2026-12-01"); after.NetProfit != before.NetProfit || after.Assets != before.Assets {
			t.Errorf("closing changed the figures")
		}
		agesOK(t, h, "company", "2026-11-30")
		agesOK(t, h, "supplier", "2026-12-20")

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
		rows, last, err := h.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		restored := newTestHotel(t, c)
		if err := restored.Restore(ctx, rows, last); err != nil {
			t.Fatal(err)
		}
		for name, o := range map[string]*Hotel{"copy": copyOf, "restored PC": restored} {
			for _, table := range []string{"ledger_parties", "party_docs", "party_allocs", "expenses"} {
				if a, b := tableText(t, h, table), tableText(t, o, table); a != b {
					t.Errorf("%s: %s differs", name, table)
				}
			}
			if s := statementsOK(t, o, "2026-11-01", "2026-12-01"); s.NetProfit != before.NetProfit || s.Assets != before.Assets {
				t.Errorf("%s: other figures", name)
			}
			agesOK(t, o, "company", "2026-12-20")
		}
	}
}

func note(did, refused map[string]int, act string, err error) {
	if err == nil {
		did[act]++
	} else {
		refused[act+" "+CodeOf(err)]++
	}
}

func tableText(t *testing.T, h *Hotel, table string) string {
	t.Helper()
	rows, err := h.db.Query(`SELECT ` + strings.Join(replicated[table], ` || '|' || `) + ` FROM ` + table + ` ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		b.WriteString(s + "\n")
	}
	return b.String()
}
