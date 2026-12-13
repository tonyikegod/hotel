package hotel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestExpenses(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	boss := Actor{ID: 1, Name: "Manager"}
	desk := Actor{ID: 2, Name: "Amaka"}

	add := func(e Expense, by Actor) Expense {
		t.Helper()
		got, err := h.AddExpense(ctx, e, by)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	diesel := add(Expense{Date: "2026-12-02", Category: "Diesel", AmountKobo: 20_000_00, PaidBy: "Petty cash", ReceiptRef: "R-881"}, boss)
	add(Expense{Date: "2026-12-10", Category: "  diesel ", AmountKobo: 5_000_00}, desk)
	add(Expense{Date: "2026-12-05", Category: "Salaries", AmountKobo: 60_000_00, Method: "transfer"}, boss)
	repairs := add(Expense{Date: "2026-12-14", Category: "Repairs", Description: "Pump", AmountKobo: 7_000_00}, desk)
	add(Expense{Date: "2026-11-20", Category: "Supplies", AmountKobo: 4_000_00}, boss)
	if diesel.Category != "Diesel" || diesel.StaffName != "Manager" || diesel.Method != "cash" || diesel.ReceiptRef != "R-881" {
		t.Fatalf("saved expense: %+v", diesel)
	}

	for _, bad := range []Expense{
		{Date: "2026-12-16", Category: "Diesel", AmountKobo: 100},            // tomorrow
		{Date: "2025-12-01", Category: "Diesel", AmountKobo: 100},            // over a year ago
		{Date: "15/12/2026", Category: "Diesel", AmountKobo: 100},            // not a date
		{Date: "2026-12-15", Category: " ", AmountKobo: 100},                 // no category
		{Date: "2026-12-15", Category: "Diesel", AmountKobo: 0},              // nothing spent
		{Date: "2026-12-15", Category: "Diesel", AmountKobo: 200_000_000_00}, // ₦200 million: a typo
		{Date: "2026-12-15", Category: "Diesel", AmountKobo: 100, Method: "cheque"},
	} {
		if _, err := h.AddExpense(ctx, bad, boss); CodeOf(err) != "invalid" {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}

	// A mistake is voided with a reason, and kept.
	if _, err := h.VoidExpense(ctx, repairs.ID, " "); CodeOf(err) != "invalid" {
		t.Fatalf("void without a reason: %v", err)
	}
	if v, err := h.VoidExpense(ctx, repairs.ID, "Entered twice"); err != nil || !v.Voided || v.VoidReason != "Entered twice" {
		t.Fatalf("void: %v %+v", err, v)
	}
	if _, err := h.VoidExpense(ctx, repairs.ID, "again"); CodeOf(err) != "bad_state" {
		t.Fatalf("second void: %v", err)
	}
	if _, err := h.VoidExpense(ctx, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("void a missing expense: %v", err)
	}

	// December's report: the two diesel entries are one category; the voided
	// repair and November's supplies don't count.
	r, err := h.Expenses(ctx, "2026-12-01", "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalKobo != 85_000_00 || r.Count != 3 || len(r.Categories) != 2 ||
		r.Categories[0] != (CategoryTotal{"Salaries", 60_000_00, 1}) || r.Categories[1] != (CategoryTotal{"Diesel", 25_000_00, 2}) ||
		r.ByMethod["cash"] != 25_000_00 || r.ByMethod["transfer"] != 60_000_00 {
		t.Fatalf("expense report: %+v", r)
	}

	// The list keeps the voided one; a front-desk view shows only their own.
	all, _ := h.ListExpenses(ctx, "2026-12-01", "2027-01-01", 0)
	mine, _ := h.ListExpenses(ctx, "2026-12-01", "2027-01-01", desk.ID)
	if len(all) != 4 || all[0].ID != repairs.ID || len(mine) != 2 {
		t.Fatalf("lists: %d all, %d mine", len(all), len(mine))
	}

	cats, _ := h.ExpenseCategories(ctx)
	if strings.Join(cats[:3], ",") != "Diesel,Salaries,Supplies" || cats[3] != "Electricity" {
		t.Fatalf("categories: %v", cats)
	}

	// The expenses reach the VPS copy.
	vps := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if got, _ := vps.Expenses(ctx, "2026-12-01", "2027-01-01"); got.TotalKobo != r.TotalKobo {
		t.Fatalf("VPS copy: %+v", got)
	}
}

func TestProfit(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	id := map[string]int64{}
	rooms, _ := h.ListRooms(ctx)
	for _, r := range rooms {
		id[r.Number] = r.ID
	}
	desk := Actor{ID: 2, Name: "Amaka"}

	// Rooms: ₦50,000 for 15–17 December, and 30 December to 2 January, of
	// which two nights (₦50,000) fall in December.
	a, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["101"], CheckIn: "2026-12-15", CheckOut: "2026-12-17", Guest: guest, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["102"], CheckIn: "2026-12-30", CheckOut: "2027-01-02", Guest: guest}); err != nil {
		t.Fatal(err)
	}
	// Other charges: laundry ₦3,000 less a ₦2,000 discount; a voided charge
	// doesn't count.
	h.AddFolioLine(ctx, a.Ref, FolioLine{Kind: "charge", Description: "Laundry", AmountKobo: 3_000_00}, desk)
	h.AddFolioLine(ctx, a.Ref, FolioLine{Kind: "discount", Description: "Loyalty", AmountKobo: 2_000_00}, desk)
	f, _ := h.AddFolioLine(ctx, a.Ref, FolioLine{Kind: "charge", Description: "Wrong", AmountKobo: 9_999_00}, desk)
	h.VoidFolioLine(ctx, a.Ref, f.Lines[len(f.Lines)-1].ID, "mistake", desk)
	// Bar: ₦3,000 paid at the bar, and ₦2,000 charged to room 101, which
	// is on the guest's bill too and must count once.
	bar, _ := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	star, _ := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", Category: "Beer", PriceKobo: 1_000_00, Active: true})
	o1, _ := h.OpenOrder(ctx, bar.ID, "Table 1", desk)
	h.AddToOrder(ctx, o1.Ref, star.ID, 3, "", desk)
	if _, err := h.PayOrder(ctx, o1.Ref, "cash", desk); err != nil {
		t.Fatal(err)
	}
	o2, _ := h.OpenOrder(ctx, bar.ID, "Room 101", desk)
	h.AddToOrder(ctx, o2.Ref, star.ID, 2, "", desk)
	if _, err := h.ChargeOrderToRoom(ctx, o2.Ref, a.Ref, desk); err != nil {
		t.Fatal(err)
	}
	h.AddFolioLine(ctx, a.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 40_000_00}, desk)
	// Spent: ₦85,000 in December, ₦4,000 in November.
	for _, e := range []Expense{{Date: "2026-12-02", Category: "Diesel", AmountKobo: 25_000_00},
		{Date: "2026-12-05", Category: "Salaries", AmountKobo: 60_000_00}, {Date: "2026-11-20", Category: "Supplies", AmountKobo: 4_000_00}} {
		if _, err := h.AddExpense(ctx, e, desk); err != nil {
			t.Fatal(err)
		}
	}

	p, err := h.Profit(ctx, "2026-12-01", "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	want := Revenue{RoomsKobo: 100_000_00, BarRestaurantKobo: 5_000_00, OtherChargesKobo: 3_000_00, DiscountsKobo: 2_000_00, TotalKobo: 106_000_00}
	if p.Revenue != want {
		t.Fatalf("revenue %+v, want %+v", p.Revenue, want)
	}
	if p.ExpensesKobo != 85_000_00 || p.ProfitKobo != 21_000_00 || p.MarginPct != 19.8 || p.MoneyReceivedKobo != 43_000_00 {
		t.Fatalf("profit: expenses %d, profit %d, margin %v, received %d", p.ExpensesKobo, p.ProfitKobo, p.MarginPct, p.MoneyReceivedKobo)
	}
	if len(p.Months) != 12 || p.Months[0].Month != "2026-01" || p.Months[11] != (MonthProfit{"2026-12", 106_000_00, 85_000_00, 21_000_00}) ||
		p.Months[10] != (MonthProfit{"2026-11", 0, 4_000_00, -4_000_00}) {
		t.Fatalf("months: %+v", p.Months)
	}
	// January gets the last night of the second stay, and no expenses yet.
	jan, _ := h.Profit(ctx, "2027-01-01", "2027-02-01")
	if jan.Revenue.TotalKobo != 25_000_00 || jan.ProfitKobo != 25_000_00 || jan.Months[11].Month != "2027-01" {
		t.Fatalf("January: %+v", jan)
	}
}
