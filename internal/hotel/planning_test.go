package hotel

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

// An order from writing to the last bill: part of it comes, some goes back,
// the store's count follows, and a bill for more than what came needs a
// reason.
func TestOrderDeliveryAndBill(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	beer, err := h.SaveStockItem(ctx, StockItem{Name: "Star", Unit: "crate", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	depot, other := party(t, h, Party{Kind: "supplier", Name: "Depot"}), party(t, h, Party{Kind: "supplier", Name: "Other"})
	order := Purchase{PartyID: depot.ID, Account: "exp:food and drinks", Lines: []PurchaseLine{
		{StockItemID: beer.ID, Qty: 10_000, PriceKobo: 9_000_00, Got: 10_000}, {Name: "Ice", Unit: "bag", Qty: 2_500, PriceKobo: 333_33}}}
	o, err := h.OrderGoods(ctx, order, "tap", false, true, accountant)
	if err != nil || o.Status != "waiting" || o.OrderedKobo != 90_833_33 || o.GotKobo != 0 {
		t.Fatalf("%v %+v", err, o)
	}
	if again, err := h.OrderGoods(ctx, order, "tap", false, true, accountant); err != nil || again.ID != o.ID {
		t.Fatalf("the same tap: %v %+v", err, again)
	}
	came := []GoodsCame{{o.Lines[0].ID, 6_000}}
	if _, err := h.ReceiveGoods(ctx, o.ID, came, "", owner); CodeOf(err) != "bad_state" {
		t.Errorf("received before it was approved: %v", err)
	}
	if o, err = h.ApprovePurchase(ctx, o.ID, owner); err != nil {
		t.Fatal(err)
	}
	bill := NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 54_000_00, Account: "exp:food and drinks", OrderID: o.ID}, Approve: true}
	if _, err := h.AddPartyDoc(ctx, bill, true, owner); CodeOf(err) != "not_received" {
		t.Errorf("billed before anything came: %v", err)
	}
	if o, err = h.ReceiveGoods(ctx, o.ID, came, "", owner); err != nil || o.GotKobo != 54_000_00 {
		t.Fatal(o, err)
	}
	if _, err := h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 5_000}}, "", owner); CodeOf(err) != "too_much" {
		t.Errorf("more than was ordered: %v", err)
	}
	onHand := func() float64 { l, _ := h.stockWhere(ctx, "id = ?", beer.ID); return l[0].OnHand }
	if onHand() != 6 {
		t.Errorf("%v crates in the store", onHand())
	}
	if d := addDoc(t, h, bill); !strings.HasPrefix(d.MatchNote, "Agrees") {
		t.Errorf("%q", d.MatchNote)
	}
	bill.Kobo, bill.Memo = 2_000_00, "Transport"
	if d := addDoc(t, h, bill); d.MatchNote != "₦2,000 more than what came on "+o.Number {
		t.Errorf("%q", d.MatchNote)
	}
	bill.PartyID = other.ID
	if _, err := h.AddPartyDoc(ctx, bill, true, owner); err == nil {
		t.Error("another supplier's order")
	}
	if _, err := h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, -1_000}}, "", owner); err == nil {
		t.Error("sent back without a reason")
	}
	if o, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, -1_000}}, "Broken", owner); err != nil || o.GotKobo != 45_000_00 || onHand() != 5 {
		t.Fatal(o, err, onHand())
	}
	if _, err := h.EndPurchase(ctx, o.ID, "The rest isn't coming", owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReceiveGoods(ctx, o.ID, came, "", owner); CodeOf(err) != "bad_state" {
		t.Errorf("received on a closed order: %v", err)
	}
	// Only the bills are in the books.
	if s := statementsOK(t, h, "2026-12-01", "2027-01-01"); closingOf(s, "std:suppliers") != -56_000_00 {
		t.Errorf("suppliers %d", closingOf(s, "std:suppliers"))
	}
	for _, l := range []PurchaseLine{{Name: "x", Qty: 0, PriceKobo: 1}, {Name: "", Qty: 1, PriceKobo: 1}, {Name: "x", Qty: math.MaxInt64, PriceKobo: 1},
		{Name: "x", Qty: 1_000_000_000, PriceKobo: maxPartyKobo}, {StockItemID: 99, Qty: 1}} {
		if _, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:diesel", Lines: []PurchaseLine{l}}, "", false, false, owner); err == nil {
			t.Errorf("ordered %+v", l)
		}
	}
	if v, err := lineValue(-1, 500); v != -1 || err != nil { // half a kobo rounds away from nought both ways
		t.Error(v, err)
	}
}

// Two deliveries noted at once never add up to more than was ordered.
func TestDeliveriesAtOnce(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:diesel", Lines: []PurchaseLine{{Name: "Diesel", Unit: "l", Qty: 100_000, PriceKobo: 1_200_00}}}, "", true, true, owner)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 30_000}}, "", owner); err != nil && CodeOf(err) != "too_much" {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if o, _ = h.Purchase(ctx, o.ID); o.Lines[0].Got != 90_000 {
		t.Errorf("%d came", o.Lines[0].Got)
	}
}

// A generator bought for ₦1,000,000, worth ₦100,000 after 7 months: every
// month's journal, the last kobo, a month skipped, a reversal and the sale.
func TestEquipmentWorkedOutByHand(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	postJournal(t, h, "general", "2026-01-10", "Generator", "std:generator", 1_000_000_00, "transfer", -1_000_000_00)
	e, err := h.SaveEquipment(ctx, Equipment{Name: "60 kVA", Account: "std:generator", DepAccount: "std:dep:power", CostKobo: 1_000_000_00, EndKobo: 100_000_00, Months: 7,
		FirstMonth: "2026-01", BoughtOn: "2026-01-10"}, owner)
	if err != nil || e.MonthKobo != 128_571_42 {
		t.Fatal(e, err)
	}
	month := func(m string) (int64, error) {
		_, total, j, err := h.MonthDepreciation(ctx, m, true, true, owner)
		if err == nil && (j.Status != "posted" || j.TotalKobo != total) {
			t.Errorf("%+v", j)
		}
		return total, err
	}
	if v, err := month("2026-01"); err != nil || v != 128_571_42 {
		t.Fatal(v, err)
	}
	if _, err := month("2026-01"); CodeOf(err) != "bad_state" {
		t.Errorf("January twice: %v", err)
	}
	if _, err := month("2026-02"); err == nil {
		t.Error("a month still to come")
	}
	c.t = time.Date(2026, 4, 3, 9, 0, 0, 0, time.UTC)
	if v, err := month("2026-03"); err != nil || v != 257_142_86 { // February was skipped
		t.Fatal(v, err)
	}
	e2 := e
	e2.Months = 70
	if _, err := h.SaveEquipment(ctx, e2, owner); CodeOf(err) != "bad_state" {
		t.Errorf("its life changed after depreciation: %v", err)
	}
	list, _ := h.WrittenJournals(ctx, "posted", 1, 10)
	if _, err := h.SaveJournal(ctx, list.Items[0], true, owner); err == nil {
		t.Error("a posted journal changed")
	}
	if _, err := h.ReverseJournal(ctx, list.Items[0].ID, "", "Wrong life", owner); err != nil {
		t.Fatal(err)
	}
	if v, err := month("2026-03"); err != nil || v != 257_142_86 {
		t.Fatalf("again after it was taken back: %d %v", v, err)
	}
	c.t = time.Date(2026, 9, 3, 9, 0, 0, 0, time.UTC)
	if v, err := month("2026-08"); err != nil || v != 514_285_72 {
		t.Fatalf("up to the end of its life: %d %v", v, err)
	}
	if _, err := month("2026-09"); err == nil {
		t.Error("depreciation past the end of its life")
	}
	l, err := h.Equipment(ctx)
	if err != nil || len(l.Items) != 1 || l.Items[0].WorthKobo != 100_000_00 || len(l.Checks) != 2 || !l.Checks[0].OK || !l.Checks[1].OK {
		t.Fatalf("%v %+v", err, l)
	}
	if _, err := h.EquipmentGone(ctx, e.ID, "2026-07-01", 0, "", "Scrapped", true, owner); err == nil {
		t.Error("gone before its last month of depreciation")
	}
	j, err := h.EquipmentGone(ctx, e.ID, "2026-09-02", 250_000_00, "transfer", "Sold to Musa", true, owner)
	if err != nil || j.Status != "posted" {
		t.Fatal(j, err)
	}
	if _, err := h.EquipmentGone(ctx, e.ID, "2026-09-02", 1, "transfer", "Sold again", true, owner); CodeOf(err) != "bad_state" {
		t.Errorf("sold twice: %v", err)
	}
	s := statementsOK(t, h, "2026-01-01", "2026-10-01")
	for key, want := range map[string]int64{"std:generator": 0, "std:dep:power": 0, "std:gain": -150_000_00, "exp:depreciation": 900_000_00, "transfer": -750_000_00} {
		if v := closingOf(s, key); v != want {
			t.Errorf("%s is %d, not %d", key, v, want)
		}
	}
	for _, bad := range []Equipment{{Account: "cash"}, {DepAccount: "std:generator"}, {CostKobo: -1}, {EndKobo: 2_000_000_00}, {Months: -1}, {FirstMonth: "2025-12"}, {BoughtOn: "2027-01-01"}} {
		x := Equipment{Name: "x", Account: "std:generator", DepAccount: "std:dep:power", CostKobo: 10, Months: 1, FirstMonth: "2026-01", BoughtOn: "2026-01-01"}
		if bad.Account != "" {
			x.Account = bad.Account
		}
		if bad.DepAccount != "" {
			x.DepAccount = bad.DepAccount
		}
		if bad.CostKobo != 0 {
			x.CostKobo = bad.CostKobo
		}
		if bad.Months != 0 {
			x.Months = bad.Months
		}
		if bad.FirstMonth != "" {
			x.FirstMonth = bad.FirstMonth
		}
		if bad.BoughtOn != "" {
			x.BoughtOn = bad.BoughtOn
		}
		x.EndKobo = bad.EndKobo
		if _, err := h.SaveEquipment(ctx, x, owner); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
}

// With two people needed, depreciation waits, can't be edited into something
// else, and can be written again once discarded.
func TestDepreciationWaitsForSomebodyElse(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	h.SaveLedgerSettings(ctx, LedgerSettings{YearMonth: 1, TwoPeople: true})
	if _, err := h.SaveEquipment(ctx, Equipment{Name: "Freezer", Account: "std:kitchen", DepAccount: "std:dep:kitchen", CostKobo: 100_01, Months: 2, FirstMonth: "2026-12", BoughtOn: "2026-12-01"}, owner); err != nil {
		t.Fatal(err)
	}
	_, _, j, err := h.MonthDepreciation(ctx, "2026-12", true, true, owner)
	if err != nil || j.Status != "waiting" || j.TotalKobo != 50_00 {
		t.Fatal(j, err)
	}
	j.Lines[0].Kobo, j.Lines[1].Kobo = 1, -1
	if _, err := h.SaveJournal(ctx, j, true, accountant); CodeOf(err) != "bad_state" {
		t.Errorf("changed by hand: %v", err)
	}
	if l, _ := h.Equipment(ctx); l.Items[0].UsedKobo != 0 {
		t.Error("it counts before it is approved")
	}
	if _, err := h.SendBackJournal(ctx, j.ID, "", true); err != nil {
		t.Fatal(err)
	}
	if _, _, j, err = h.MonthDepreciation(ctx, "2026-12", true, true, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PostJournal(ctx, j.ID, accountant); err != nil {
		t.Fatal(err)
	}
	if l, _ := h.Equipment(ctx); l.Items[0].UsedKobo != 50_00 {
		t.Errorf("%+v", l.Items[0])
	}
}

// A budget beside the books: a financial year from April, versions, approval,
// and figures that are the profit and loss's own.
func TestBudgetBesideTheBooks(t *testing.T) {
	ctx := context.Background()
	h, _ := randomMonth(t, 3)
	h.SaveLedgerSettings(ctx, LedgerSettings{YearMonth: 4, TwoPeople: true})
	var plan [12]int64
	plan[7] = 500_000_00 // November
	b, err := h.SaveBudget(ctx, 2026, []BudgetRow{{Key: "exp:diesel", Plan: plan}}, "First", true, true, owner)
	if err != nil || b.Status != "waiting" || b.Version != 1 || b.Months[0] != "2026-04" || b.Over != 8 {
		t.Fatalf("%v %+v", err, b)
	}
	if _, err := h.ApproveBudget(ctx, 2026, 1, owner); CodeOf(err) != "not_allowed" {
		t.Errorf("approved by its writer: %v", err)
	}
	if b, err = h.ApproveBudget(ctx, 2026, 1, accountant); err != nil || b.Status != "approved" {
		t.Fatal(err)
	}
	s := statementsOK(t, h, "2026-11-01", "2026-12-01")
	var net int64
	for _, r := range b.Rows {
		if r.Type == AccIncome {
			net += r.Actual[7]
		} else {
			net -= r.Actual[7]
		}
		if r.Key == "exp:diesel" && r.Plan != plan {
			t.Errorf("%+v", r)
		}
	}
	if net != s.NetProfit.Kobo || net == 0 {
		t.Errorf("November here is %d, profit and loss says %d", net, s.NetProfit.Kobo)
	}
	plan[0] = 1_00
	if b, err = h.SaveBudget(ctx, 2026, []BudgetRow{{Key: "exp:diesel", Plan: plan}}, "", false, false, owner); err != nil || b.Version != 2 {
		t.Fatal(err)
	}
	if now, _ := h.Budget(ctx, 2026, 0); now.Version != 1 || now.Waiting != 2 {
		t.Errorf("the approved one stays until the new one is approved: %+v", now.Version)
	}
	h.ApproveBudget(ctx, 2026, 2, accountant)
	if now, _ := h.Budget(ctx, 2026, 0); now.Version != 2 {
		t.Errorf("version %d", now.Version)
	}
	if old, _ := h.Budget(ctx, 2026, 1); old.Status != "replaced" {
		t.Errorf("version 1 is %s", old.Status)
	}
	for _, r := range []BudgetRow{{Key: "cash", Plan: plan}, {Key: "nothing", Plan: plan}, {Key: "exp:rent"}, {Key: "exp:rent", Plan: [12]int64{-1}}} {
		if _, err := h.SaveBudget(ctx, 2026, []BudgetRow{r}, "", false, false, owner); err == nil {
			t.Errorf("budgeted %+v", r)
		}
	}
}

func TestShiftDecision(t *testing.T) {
	ctx := context.Background()
	h, _, _ := creditHotel(t)
	desk := Actor{ID: 7, Name: "Bisi"}
	s, err := h.OpenShift(ctx, 10_000_00, desk)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReviewShift(ctx, s.ID, "accepted", "x", owner); CodeOf(err) != "bad_state" {
		t.Errorf("while open: %v", err)
	}
	h.CloseShift(ctx, s.ID, ShiftClose{CountedCashKobo: 9_000_00, Note: "Don't know"}, desk)
	before := statementsOK(t, h, "2026-12-01", "2027-01-01")
	if _, err := h.ReviewShift(ctx, s.ID, "accepted", "Fine", desk); CodeOf(err) != "not_allowed" {
		t.Errorf("one's own: %v", err)
	}
	if _, err := h.ReviewShift(ctx, s.ID, "recover", "", owner); err == nil {
		t.Error("without saying why")
	}
	got, err := h.ReviewShift(ctx, s.ID, "recover", "Change given wrongly", owner)
	if err != nil || got.Review != "recover" || got.ReviewName != owner.Name || got.CashDiffKobo != -1_000_00 || got.CountedCashKobo != 9_000_00 {
		t.Fatal(got, err)
	}
	if after := statementsOK(t, h, "2026-12-01", "2027-01-01"); after.NetProfit != before.NetProfit {
		t.Error("the decision changed the books")
	}
}

// Everything above is on the VPS copy and on a PC restored from it.
func TestPlanningReplicates(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:diesel", Lines: []PurchaseLine{{Name: "Diesel", Qty: 5_000, PriceKobo: 1_000_00}}}, "", true, true, owner)
	if err != nil {
		t.Fatal(err)
	}
	h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 5_000}}, "", owner)
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 5_000_00, Account: "exp:diesel", OrderID: o.ID}})
	h.SaveEquipment(ctx, Equipment{Name: "TV", Account: "std:computers", DepAccount: "std:dep:computers", CostKobo: 90_00, Months: 3, FirstMonth: "2026-12", BoughtOn: "2026-12-01"}, owner)
	if _, _, _, err := h.MonthDepreciation(ctx, "2026-12", true, true, owner); err != nil {
		t.Fatal(err)
	}
	h.SaveBudget(ctx, 2026, []BudgetRow{{Key: "exp:diesel", Plan: [12]int64{5}}}, "", true, true, owner)
	list, err := h.ChangesAfter(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	copyOf, restored := newTestHotel(t, c), newTestHotel(t, c)
	for range 2 {
		if _, err := copyOf.ApplyChanges(ctx, list); err != nil {
			t.Fatal(err)
		}
	}
	rows, last, err := h.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Restore(ctx, rows, last); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"purchase_orders", "purchase_lines", "purchase_receipts", "party_docs", "ledger_assets", "ledger_asset_months", "ledger_budgets", "ledger_budget_lines", "journals"} {
		mine := tableText(t, h, table)
		if mine == "" {
			t.Errorf("nothing in %s: the test covers less than it says", table)
		}
		if mine != tableText(t, copyOf, table) || mine != tableText(t, restored, table) {
			t.Errorf("%s differs", table)
		}
	}
}
