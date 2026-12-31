package hotel

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func centreOf(r CentreReport, key string) CentreProfit {
	for _, c := range r.Centres {
		if c.Key == key {
			return c
		}
	}
	return CentreProfit{}
}

func spend(t *testing.T, h *Hotel, account string, kobo int64, date string) {
	t.Helper()
	j, err := h.SaveJournal(context.Background(), Journal{Date: date, Kind: "adjusting", Memo: "Spent", Lines: []JournalLine{{Key: account, Kobo: kobo}, {Key: "transfer", Kobo: -kobo}}}, true, owner)
	must(t, err)
	_, err = h.PostJournal(context.Background(), j.ID, owner)
	must(t, err)
}

// Every figure here was worked out on paper.
func TestProfitByDepartmentByHand(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	bar, err := h.SaveOutlet(ctx, Outlet{Name: "Pool bar", Active: true})
	must(t, err)
	barKey := fmt.Sprintf("outlet:%d", bar.ID)
	m, err := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", PriceKobo: 1000_00, Active: true})
	must(t, err)
	o, err := h.OpenOrder(ctx, bar.ID, "T1", owner)
	must(t, err)
	_, err = h.AddToOrder(ctx, o.Ref, m.ID, 30, "", owner)
	must(t, err)
	_, err = h.PayOrder(ctx, o.Ref, "cash", owner)
	must(t, err)
	today := h.Today()
	spend(t, h, "exp:diesel", 10_000_01, today)
	spend(t, h, "exp:food and drinks", 12_000_00, today)
	spend(t, h, "exp:repairs", 500_00, today)
	from, to := today[:7]+"-01", "2027-01-01"

	r, err := h.ProfitByCentre(ctx, from, to)
	must(t, err)
	if b := centreOf(r, barKey); !r.NoRule || b.IncomeKobo != 30_000_00 || b.CostKobo != 0 {
		t.Fatalf("%+v", r)
	}
	if n := centreOf(r, centreNone); n.CostKobo != 22_500_01 {
		t.Fatalf("costs nobody was given: %+v", n)
	}
	// Diesel: 60% rooms, 30% bar, 10% shared. ₦10,000.01 is 6,000.006 +
	// 3,000.003 + 1,000.001, so the odd kobo goes to the rooms.
	rule := ShareRule{FromDate: from, Spread: "income", Note: "Metered in November", Lines: []ShareLine{
		{"exp:diesel", centreRooms, 6000}, {"exp:diesel", barKey, 3000}, {"exp:diesel", centreShared, 1000}, {"exp:food and drinks", barKey, 10000}}}
	made, err := h.SaveShareRule(ctx, rule, true, true, owner)
	if err != nil || made.Status != "approved" || len(made.Lines) != 4 {
		t.Fatal(made, err)
	}
	r, err = h.ProfitByCentre(ctx, from, to)
	must(t, err)
	b, rooms, shared, none := centreOf(r, barKey), centreOf(r, centreRooms), centreOf(r, centreShared), centreOf(r, centreNone)
	if b.CostKobo != 15_000_00 || b.OwnKobo != 15_000_00 || b.MarginBP != 5000 || b.SharedKobo != 1_000_00 || b.ProfitKobo != 14_000_00 {
		t.Errorf("bar: %+v", b)
	}
	if rooms.CostKobo != 6_000_01 || rooms.SharedKobo != 0 || shared.CostKobo != 1_000_00 || shared.ProfitKobo != 0 || none.CostKobo != 500_00 {
		t.Errorf("%+v\n%+v\n%+v", rooms, shared, none)
	}
	books, err := h.Statements(ctx, from, to)
	must(t, err)
	if r.Total.ProfitKobo != books.NetProfit.Kobo || r.Total.ProfitKobo != 7_499_99 || r.Total.SharedKobo != 0 {
		t.Errorf("the books say %d, the departments %d", books.NetProfit.Kobo, r.Total.ProfitKobo)
	}
	if r.RoomsAvail == 0 || r.ProfitPAR != perRoom(7_499_99, r.RoomsAvail) {
		t.Errorf("%d rooms, %d each", r.RoomsAvail, r.ProfitPAR)
	}

	for what, change := range map[string]func(*ShareRule){
		"not all of it":      func(r *ShareRule) { r.Lines = r.Lines[:2] },
		"income given away":  func(r *ShareRule) { r.Lines[3].Account = fmt.Sprintf("sales:%d", bar.ID) },
		"money given away":   func(r *ShareRule) { r.Lines[3].Account = "cash" },
		"no such department": func(r *ShareRule) { r.Lines[3].Centre = "outlet:99" },
		"no reason":          func(r *ShareRule) { r.Note = "" },
		"half a month":       func(r *ShareRule) { r.FromDate = "2026-12-15" },
		"twice the same":     func(r *ShareRule) { r.Lines = append(r.Lines, r.Lines[3]) },
	} {
		x := rule
		x.Lines = append([]ShareLine{}, rule.Lines...)
		change(&x)
		if _, err := h.SaveShareRule(ctx, x, true, true, owner); err == nil {
			t.Errorf("allowed: %s", what)
		}
	}
	if _, err := h.db.Exec(`UPDATE share_rule_lines SET bp = 1`); err == nil {
		t.Error("an approved rule was changed")
	}
}

func TestShareRulesWaitAndKeepClosedMonths(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	spend(t, h, "exp:diesel", 100_00, h.Today())
	c.t = time.Date(2027, 1, 20, 9, 0, 0, 0, time.UTC)
	spend(t, h, "exp:diesel", 100_00, h.Today())
	give := func(from, centre string) ShareRule {
		return ShareRule{FromDate: from, Spread: "none", Note: "x", Lines: []ShareLine{{"exp:diesel", centre, 10000}}}
	}
	_, err := h.SaveShareRule(ctx, give("2026-12-01", centreRooms), true, true, owner)
	must(t, err)
	_, err = h.SaveShareRule(ctx, give("2027-01-01", centreServices), true, true, owner)
	must(t, err)
	r, err := h.ProfitByCentre(ctx, "2026-12-01", "2027-02-01")
	must(t, err)
	if centreOf(r, centreRooms).CostKobo != 100_00 || centreOf(r, centreServices).CostKobo != 100_00 || len(r.Rules) != 2 {
		t.Fatalf("each month keeps its own rule: %+v", r.Centres)
	}
	_, err = h.SaveLedgerSettings(ctx, LedgerSettings{TwoPeople: true, YearMonth: 1})
	must(t, err)
	w, err := h.SaveShareRule(ctx, give("2027-01-01", centreShared), true, true, owner)
	must(t, err)
	if w.Status != "waiting" {
		t.Fatalf("%+v", w)
	}
	if _, err := h.EndShareRule(ctx, w.ID, false, owner); CodeOf(err) != "not_allowed" {
		t.Errorf("approved their own: %v", err)
	}
	if r, _ := h.ProfitByCentre(ctx, "2027-01-01", "2027-02-01"); centreOf(r, centreServices).CostKobo != 100_00 {
		t.Error("a rule that waits already counts")
	}
	if w, err = h.EndShareRule(ctx, w.ID, false, accountant); err != nil || w.Status != "approved" {
		t.Fatal(w, err)
	}
	if r, _ := h.ProfitByCentre(ctx, "2027-01-01", "2027-02-01"); centreOf(r, centreShared).CostKobo != 100_00 {
		t.Error("the approved rule doesn't count")
	}
	_, err = h.CloseMonth(ctx, "2026-12-01", "2027-01-01", "", accountant)
	must(t, err)
	if _, err := h.SaveShareRule(ctx, give("2026-12-01", centreShared), true, true, owner); err == nil {
		t.Error("a closed month was given other rules")
	}
	if r, _ := h.ProfitByCentre(ctx, "2026-12-01", "2027-01-01"); centreOf(r, centreRooms).CostKobo != 100_00 {
		t.Error("the closed month changed")
	}
}

// Whatever the rules, the departments add up to the books.
func TestProfitAlwaysAddsUpToTheBooks(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	r := rand.New(rand.NewPCG(226, 1))
	outlets := []string{centreRooms, centreServices, centreShared}
	for _, n := range []string{"Bar", "Kitchen", "Pool"} {
		o, err := h.SaveOutlet(ctx, Outlet{Name: n, Active: true})
		must(t, err)
		outlets = append(outlets, fmt.Sprintf("outlet:%d", o.ID))
		m, err := h.SaveMenuItem(ctx, MenuItem{OutletID: o.ID, Name: n, PriceKobo: 1 + r.Int64N(900_000), Active: true})
		must(t, err)
		ord, err := h.OpenOrder(ctx, o.ID, "x", owner)
		must(t, err)
		h.AddToOrder(ctx, ord.Ref, m.ID, 1+r.IntN(40), "", owner)
		_, err = h.PayOrder(ctx, ord.Ref, "cash", owner)
		must(t, err)
	}
	rules, err := h.ShareRules(ctx)
	must(t, err)
	start := h.Today()[:7]
	for month := range 5 {
		first := mustDate(start+"-01").AddDate(0, month, 0)
		c.t = first.AddDate(0, 0, 20).Add(9 * time.Hour)
		for range 25 {
			a := rules.Accounts[r.IntN(len(rules.Accounts))]
			spend(t, h, a.Key, 1+r.Int64N(5_000_000_00), h.Today())
		}
		rule := ShareRule{FromDate: first.Format(dateLayout), Spread: []string{"none", "income"}[r.IntN(2)], Note: "x"}
		for _, a := range rules.Accounts {
			left := int64(10000)
			for _, i := range r.Perm(len(outlets))[:1+r.IntN(4)] {
				n := 1 + r.Int64N(left)
				if left -= n; n > 0 {
					rule.Lines = append(rule.Lines, ShareLine{a.Key, outlets[i], n})
				}
				if left == 0 {
					break
				}
			}
			if left > 0 {
				rule.Lines[len(rule.Lines)-1].BP += left
			}
		}
		if r.IntN(4) > 0 {
			_, err := h.SaveShareRule(ctx, rule, true, true, owner)
			must(t, err)
		}
		salaries, err := h.Payroll(ctx, h.Today()[:7])
		must(t, err)
		_, err = h.WritePayroll(ctx, h.Today()[:7], []PayrollLine{{Centre: centreRooms, GrossKobo: 1 + r.Int64N(1e9), EmployerKobo: r.Int64N(1e6)}, {Centre: centreShared, GrossKobo: 1 + r.Int64N(1e9)}}, salaries.AlreadyKobo != 0, true, owner)
		must(t, err)
		for _, p := range [][2]string{{first.Format(dateLayout), first.AddDate(0, 1, 0).Format(dateLayout)}, {start + "-01", first.AddDate(0, 1, 0).Format(dateLayout)}, {first.AddDate(0, 0, 3).Format(dateLayout), first.AddDate(0, 0, 21).Format(dateLayout)}} {
			got, err := h.ProfitByCentre(ctx, p[0], p[1])
			must(t, err)
			books, err := h.Statements(ctx, p[0], p[1])
			must(t, err)
			var profit, shared int64
			for _, x := range got.Centres {
				profit, shared = profit+x.ProfitKobo, shared+x.SharedKobo
			}
			if profit != books.NetProfit.Kobo || got.Total.ProfitKobo != profit || shared != 0 {
				t.Fatalf("%v: departments %d, books %d, shared left %d", p, profit, books.NetProfit.Kobo, shared)
			}
		}
	}
}

func TestPayrollByHand(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	lines := []PayrollLine{
		{Centre: centreRooms, People: 4, GrossKobo: 400_000_00, PayeKobo: 20_000_50, PensionKobo: 32_000_00, NhfKobo: 1_000_00, AdvanceKobo: 15_000_00, EmployerKobo: 40_000_00},
		{Centre: centreShared, People: 2, GrossKobo: 300_000_00, PayeKobo: 18_000_00, PensionKobo: 24_000_00, EmployerKobo: 30_000_00},
	}
	p, err := h.WritePayroll(ctx, "2026-12", lines, false, true, owner)
	must(t, err)
	want := map[string]int64{payGross: 700_000_00, payEmployer: 70_000_00, "std:wagesowed": -589_999_50, "std:paye": -38_000_50,
		"std:pension": -126_000_00, "std:nhf": -1_000_00, "std:staffadvance": -15_000_00}
	if p.Journal == nil || p.Journal.Status != "posted" || len(p.Journal.Lines) != len(want) || p.Total.NetKobo != 589_999_50 || p.AlreadyKobo != 0 {
		t.Fatalf("%+v", p)
	}
	for _, l := range p.Journal.Lines {
		if want[l.Key] != l.Kobo {
			t.Errorf("%s: %d, want %d", l.Key, l.Kobo, want[l.Key])
		}
	}
	r, err := h.ProfitByCentre(ctx, "2026-12-01", "2027-01-01")
	must(t, err)
	if centreOf(r, centreRooms).CostKobo != 440_000_00 || centreOf(r, centreShared).CostKobo != 330_000_00 || centreOf(r, centreNone).CostKobo != 0 {
		t.Errorf("%+v", r.Centres)
	}
	if _, err := h.WritePayroll(ctx, "2026-12", lines, true, true, owner); CodeOf(err) != "bad_state" {
		t.Errorf("one month written twice: %v", err)
	}
	// Reversed: every account and department is back at nothing, and it can be
	// written again.
	_, err = h.ReverseJournal(ctx, p.Journal.ID, "", "Wrong month", owner)
	must(t, err)
	if r, _ = h.ProfitByCentre(ctx, "2026-12-01", "2027-01-01"); len(r.Centres) != 0 && r.Total.CostKobo != 0 {
		t.Errorf("after reversing: %+v", r.Centres)
	}
	for _, x := range r.Centres {
		if x.CostKobo != 0 {
			t.Errorf("%s keeps %d", x.Name, x.CostKobo)
		}
	}
	// Salaries already in the books another way are said, not doubled.
	spend(t, h, payGross, 5_000_00, h.Today())
	if _, err := h.WritePayroll(ctx, "2026-12", lines, false, true, owner); CodeOf(err) != "needs_confirm" || !strings.Contains(err.Error(), "₦5,000") {
		t.Errorf("%v", err)
	}
	if p, err = h.WritePayroll(ctx, "2026-12", lines, true, true, owner); err != nil || p.AlreadyKobo != 5_000_00 {
		t.Errorf("%v %+v", err, p)
	}
	for what, l := range map[string]PayrollLine{
		"more kept than earned": {Centre: centreRooms, GrossKobo: 10, PayeKobo: 11}, "below nothing": {Centre: centreRooms, GrossKobo: -1},
		"nothing": {Centre: centreRooms}, "nowhere": {Centre: "outlet:7", GrossKobo: 1}} {
		if _, err := h.WritePayroll(ctx, "2026-11", []PayrollLine{l}, true, true, owner); err == nil {
			t.Errorf("allowed: %s", what)
		}
	}
	if _, err := h.WritePayroll(ctx, "2027-01", lines, true, true, owner); err == nil {
		t.Error("a month to come")
	}
}

func TestReadPayrollFile(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	list, err := h.ReadPayroll(ctx, "\ufeffDepartment,People,Gross (₦),PAYE,Employer pension\nRooms,4,\"400,000.05\",20000,\nshared,2,₦300000,,1.5\n\n")
	if err != nil || len(list) != 2 || list[0].GrossKobo != 400_000_05 || list[0].NetKobo != 380_000_05 || list[1].EmployerKobo != 150 || list[1].Centre != centreShared {
		t.Fatalf("%v %+v", err, list)
	}
	for _, bad := range []string{"", "Department,Gross\n", "Name,Department,Gross\nAda,Rooms,5\n", "Department,Gross\nRooms,5.001\n", "Department,Gross\nRooms,1e5\n",
		"Department,Gross\nSpa,5\n", "Department,Gross\nRooms,5\nRooms,6\n", "Department\nRooms\n", "Department,Gross\nRooms,=5+5\n", "Department,Gross\nRooms,99999999999999999999\n", "Department,Gross\nRooms,-5\n"} {
		if l, err := h.ReadPayroll(ctx, bad); err == nil {
			t.Errorf("%q read as %+v", bad, l)
		}
	}
}

func TestStockAndProfitReplicate(t *testing.T) {
	ctx := context.Background()
	h, c, it := stockHotel(t, "Star")
	h.MoveStock(ctx, it[0].ID, "receive", 2, "", owner)
	sign(t, h, StockOpeningLine{Item: it[0].ID, Units: 2_000, Kobo: 5})
	h.MoveStock(ctx, it[0].ID, "receive", 2, "", owner)
	must(t, h.SetStockCost(ctx, lastMove(t, h), 7, "x", false, owner))
	_, err := h.SaveShareRule(ctx, ShareRule{FromDate: "2026-12-01", Spread: "none", Note: "x", Lines: []ShareLine{{"exp:diesel", centreRooms, 10000}}}, true, true, owner)
	must(t, err)
	_, err = h.WritePayroll(ctx, "2026-12", []PayrollLine{{Centre: centreRooms, GrossKobo: 5}}, false, true, owner)
	must(t, err)
	list, err := h.ChangesAfter(ctx, 0, 1000)
	must(t, err)
	copyOf, restored := newTestHotel(t, c), newTestHotel(t, c)
	for range 2 {
		_, err := copyOf.ApplyChanges(ctx, list)
		must(t, err)
	}
	rows, last, err := h.Snapshot(ctx)
	must(t, err)
	must(t, restored.Restore(ctx, rows, last))
	for _, table := range []string{"stock_openings", "stock_opening_lines", "stock_costs", "stock_policies", "stock_journal", "share_rules", "share_rule_lines", "payroll_lines"} {
		mine := tableText(t, h, table)
		if mine == "" || mine != tableText(t, copyOf, table) || mine != tableText(t, restored, table) {
			t.Errorf("%s differs, or holds nothing", table)
		}
	}
}

// The list of what waits names each thing once, on its own page, and only to
// somebody who can do it.
func TestAccountsTodo(t *testing.T) {
	ctx := context.Background()
	h, c, it := stockHotel(t, "Star")
	boss := Staff{ID: 1, perms: map[Perm]bool{PermReportView: true, PermLedgerWrite: true, PermLedgerPost: true, PermLedgerClose: true, PermPayroll: true}}
	list := func(st Staff) (out []string) {
		t.Helper()
		l, err := h.AccountsTodoFor(ctx, st)
		must(t, err)
		for _, x := range l {
			out = append(out, fmt.Sprintf("%s %s %d %d %s", x.Key, x.Tab, x.N, x.Kobo, x.Name))
		}
		return out
	}
	same := func(what string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%s:\ngot  %q\nwant %q", what, got, want)
		}
	}
	same("a new hotel", list(boss))
	depot, acme := party(t, h, Party{Kind: "supplier", Name: "Depot"}), party(t, h, Party{Kind: "company", Name: "Acme", LimitKobo: 1_000_000_00})
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", DueDate: "2026-12-04", Kobo: 700_00, Account: "exp:diesel"}})
	late := addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: acme.ID, Kind: "opening", Date: "2026-11-20", DueDate: "2026-11-30", Kobo: 900_00, Memo: "From before"}})
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: acme.ID, Kind: "receipt", Date: "2026-12-01", Kobo: 400_00, Account: "cash"}})
	h.MoveStock(ctx, it[0].ID, "receive", 2, "", owner)
	sign(t, h, StockOpeningLine{Item: it[0].ID, Units: 2_000, Kobo: 5})
	h.MoveStock(ctx, it[0].ID, "receive", 2, "", owner)
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:diesel", Lines: []PurchaseLine{{Name: "Diesel", Qty: 1_000, PriceKobo: 300_00}}}, "", true, true, owner)
	must(t, err)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 1_000}}, "", owner)
	must(t, err)
	want := []string{"late companies 1 90000 Acme", "pay suppliers 1 70000 Depot", "unbilled unbilled 1 30000 ", "cost deliveries 1 0 "}
	same("bills, orders and stock", list(boss), want...)
	same("a reader", list(Staff{ID: 2, perms: map[Perm]bool{PermReportView: true}}))
	// Disputed bills are being talked about: nobody is told to chase them.
	_, err = h.DisputePartyDoc(ctx, late.ID, "Wrong room")
	must(t, err)
	same("in dispute", list(boss), want[1:]...)
	// With two people, what somebody wrote waits for another.
	_, err = h.SaveLedgerSettings(ctx, LedgerSettings{TwoPeople: true, YearMonth: 1})
	must(t, err)
	_, err = h.SaveJournal(ctx, Journal{Date: h.Today(), Kind: "general", Memo: "Rent", Lines: []JournalLine{{Key: "exp:rent", Kobo: 5}, {Key: "cash", Kobo: -5}}}, true, Actor{ID: 1, Name: "Boss"})
	must(t, err)
	same("their own journal", list(boss), want[1:]...)
	other := boss
	other.ID = 9
	same("somebody else's", list(other), append([]string{"approve journals 1 0 "}, want[1:]...)...)
	// The month is over: it can be closed, and salaries once written are expected again.
	_, err = h.SaveLedgerSettings(ctx, LedgerSettings{YearMonth: 1})
	must(t, err)
	_, err = h.WritePayroll(ctx, "2026-12", []PayrollLine{{Centre: centreRooms, GrossKobo: 5}}, false, true, owner)
	must(t, err)
	c.t = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	if got := list(Staff{ID: 9, perms: map[Perm]bool{PermPayroll: true}}); len(got) != 0 {
		t.Errorf("nothing is missing yet: %q", got)
	}
	c.t = time.Date(2027, 2, 2, 9, 0, 0, 0, time.UTC)
	got := list(Staff{ID: 9, perms: map[Perm]bool{PermPayroll: true, PermLedgerClose: true}})
	if len(got) != 2 || got[0] != "salaries salaries 1 0 2027-01" || !strings.HasPrefix(got[1], "close closing ") {
		t.Errorf("%q", got)
	}
}
