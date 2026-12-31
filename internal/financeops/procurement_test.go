package financeops

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func procurementFixture() (ReviewWindow, []PurchaseEvent) {
	w := ReviewWindow{"hotel", "NGN", "2026-11-30", "2026-12-31", "fixture-v1"}
	ev := func(id, kind, parent string, units, amount int64) PurchaseEvent {
		return PurchaseEvent{Property: w.Property, ID: id, Kind: kind, Parent: parent, Units: units, Kobo: amount, Date: "2026-12-01", Maker: "buyer", Checker: "manager"}
	}
	v := ev("vendor", "supplier", "", 0, 0)
	v.Reference = "S-01"
	v.TermDays = 10
	request := ev("po", "request", "vendor", 10, 200)
	request.Item = "rice"
	request.Unit = "gram"
	receipt := ev("r", "receipt", "po", 6, 0)
	receipt.Rejected = 1
	bill := ev("b", "invoice", "r", 5, 200)
	bill.Reference = " Inv 1 "
	bill.Due = "2026-12-11"
	bill.Total = 1050
	bill.Discount = 50
	bill.Freight = 30
	bill.Tax = 70
	pay := ev("p", "payment", "b", 0, 300)
	pay.Date = "2026-12-12"
	pay.Reference = "match1"
	ret := ev("ret", "return", "r", 1, 0)
	ret.Reason = "damaged"
	dep := ev("deposit", "deposit", "vendor", 0, 40)
	dep.Reference = "deposit1"
	return w, []PurchaseEvent{v, request, ev("approve", "approve", "po", 0, 0), receipt, ev("r2", "receipt", "po", 3, 0), ret, bill, ev("a", "accept", "b", 0, 0), dep, ev("credit", "credit", "b", 0, 100), ev("debit", "debit", "b", 0, 20), pay}
}
func TestProcurementReplay(t *testing.T) {
	w, e := procurementFixture()
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := ReviewPurchases(t.Context(), w, append(e[:len(e):len(e)], e[11]), nil)
			if err != nil || r.Outstanding != 670 || r.Deposits != 40 || r.Aging[1] != 670 || r.Tax != 70 || len(r.Bills) != 1 || r.Bills[0].DaysOverdue != 20 || r.Orders[0].Unbilled != 3 || r.Orders[0].Backorder != 2 || r.Difference != nil {
				t.Errorf("%+v %v", r, err)
			}
		}()
	}
	wg.Wait()
	w.AsOf = "2026-12-10"
	gl := int64(980)
	r, err := ReviewPurchases(t.Context(), w, e, &gl)
	if err != nil || r.Outstanding != 970 || r.Aging[0] != 970 || *r.Difference != -10 {
		t.Fatal(r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = ReviewPurchases(ctx, w, e, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestProcurementBoundaries(t *testing.T) {
	w, e := procurementFixture()
	for name, change := range map[string]func([]PurchaseEvent){
		"no self approval":      func(x []PurchaseEvent) { x[2].Checker = "Buyer" },
		"tenant":                func(x []PurchaseEvent) { x[6].Property = "other" },
		"late":                  func(x []PurchaseEvent) { x[0].Date = w.ClosedThrough },
		"overdelivery":          func(x []PurchaseEvent) { x[4].Units = 5 },
		"excess return":         func(x []PurchaseEvent) { x[5].Units = 7 },
		"service lacks signoff": func(x []PurchaseEvent) { x[1].Service = true },
		"payment too large":     func(x []PurchaseEvent) { x[11].Kobo = 971 },
		"payment duplicate":     func(x []PurchaseEvent) { x[11].Reference = " Deposit1 " },
		"missing approval":      func(x []PurchaseEvent) { x[2].Kind = "cancel"; x[2].Reason = "withdrawn" },
		"replay conflict":       func(x []PurchaseEvent) { x[4].ID = "r" },
		"overbilling":           func(x []PurchaseEvent) { x[6].Units = 6 },
		"discount":              func(x []PurchaseEvent) { x[6].Discount = -1 },
		"changed price":         func(x []PurchaseEvent) { x[6].Kobo++ },
		"extra tax":             func(x []PurchaseEvent) { x[3].Tax = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			x := append([]PurchaseEvent{}, e...)
			change(x)
			if r, err := ReviewPurchases(t.Context(), w, x, nil); err == nil || len(r.Bills) != 0 {
				t.Fatal(r, err)
			}
		})
	}
	// A second service PO cannot reuse a supplier invoice reference.
	y := append([]PurchaseEvent{}, e[:8]...)
	for _, i := range []int{1, 2, 3, 6} {
		x := e[i]
		x.ID += "2"
		if i == 1 {
			x.Service = true
		} else {
			x.Parent += "2"
		}
		if i == 3 {
			x.Kind = "service"
			x.ID = "rs"
		}
		if i == 6 {
			x.Reference = "inv    1"
			x.Parent = "rs"
		}
		y = append(y, x)
	}
	r, err := ReviewPurchases(t.Context(), w, y, nil)
	if err != nil || len(r.Bills) != 1 || len(r.Issues) < 1 || r.Issues[0].Reason != "duplicate invoice" || !r.Orders[1].Service {
		t.Fatal(r, err)
	}
	y[len(y)-1].Reference = "new"
	r, err = ReviewPurchases(t.Context(), w, y, nil)
	if err != nil || len(r.Bills) != 2 || r.Outstanding != 1050 {
		t.Fatal(r, err)
	}
	dispute := PurchaseEvent{Property: w.Property, ID: "hold", Kind: "dispute", Parent: "b", Date: "2026-12-12", Maker: "m", Checker: "c", Reason: "quantity"}
	reverse := dispute
	reverse.ID = "undo"
	reverse.Kind = "reverse"
	reverse.Parent = "p"
	r, err = ReviewPurchases(t.Context(), w, append(e, reverse, dispute), nil)
	if err != nil || r.Disputed != 970 || r.Outstanding != 970 {
		t.Fatal(r, err)
	}
	if _, err = ReviewPurchases(t.Context(), w, append(e[:11:11], dispute, e[11]), nil); err == nil {
		t.Fatal("payment during dispute")
	}
}
