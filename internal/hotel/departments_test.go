package hotel

import (
	"context"
	"hms/internal/store"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestDepartmentBalances(t *testing.T) {
	ctx := context.Background()
	h, c, out, by := posSetup(t)
	a, _ := h.SaveStockItem(ctx, StockItem{Name: "Rice", Unit: "kg", Category: "Food", Active: true})
	b, _ := h.SaveStockItem(ctx, StockItem{Name: "Oil", Unit: "l", Active: true})
	for _, i := range []int64{a.ID, b.ID} {
		if _, e := h.MoveStock(ctx, i, "receive", 10, "", by); e != nil {
			t.Fatal(e)
		}
	}
	act := func(s StockAction) {
		t.Helper()
		if e := h.StockAction(ctx, s, by); e != nil {
			t.Fatal(s, e)
		}
	}
	check := func(h *Hotel, total, main, bar, kitchen float64) {
		t.Helper()
		v, e := h.Departments(ctx, h.Today(), h.Today())
		if e != nil {
			t.Fatal(e)
		}
		var sum int64
		for _, m := range v.Balances {
			sum += units(m[a.ID])
		}
		items, e := h.ListStock(ctx)
		if e != nil || sum != units(total) || v.Balances[1][a.ID] != main || v.Balances[2][a.ID] != bar || v.Balances[3][a.ID] != kitchen || items[1].OnHand != total || items[1].Category != "Food" {
			t.Fatal(items, v, e)
		}
	}
	check(h, 10, 10, 0, 0)
	act(StockAction{Kind: "request", Item: a.ID, To: 2, Qty: 4})
	if h.StockAction(ctx, StockAction{Kind: "dispatch", Request: 1}, by) == nil {
		t.Fatal("issued before approval")
	}
	act(StockAction{Kind: "approve", Request: 1})
	for range 2 {
		act(StockAction{Kind: "dispatch", Request: 1})
	}
	check(h, 10, 6, 4, 0)
	act(StockAction{Kind: "assign", Outlet: out.ID, To: 2})
	act(StockAction{Kind: "transfer", Item: b.ID, From: 1, To: 2, Qty: 1})
	act(StockAction{Kind: "transfer", Item: a.ID, From: 2, To: 3, Qty: 1.125})
	check(h, 10, 6, 2.875, 1.125)
	act(StockAction{Kind: "waste", Item: a.ID, From: 3, Qty: .025, Note: "damaged"})
	act(StockAction{Kind: "count", Item: a.ID, From: 3, Qty: 1.2})
	check(h, 10.075, 6, 2.875, 1.2)
	m, e := h.SaveMenuItem(ctx, MenuItem{Name: "Fried rice", Shop: true, Active: true, PriceKobo: 350000, OutletID: out.ID, StockItemID: &a.ID, StockQty: .250, Recipe: []Ingredient{{b.ID, .010}}})
	if e != nil {
		t.Fatal(e)
	}
	o, _ := h.OpenOrder(ctx, out.ID, "Table", by)
	if _, e = h.AddToOrder(ctx, o.Ref, m.ID, 12, "", by); CodeOf(e) != "out_of_stock" {
		t.Fatal("shop used stock from another department", e)
	}
	o = add(t, h, o.Ref, m, 3)
	check(h, 9.325, 6, 2.125, 1.2)
	v, _ := h.Departments(ctx, h.Today(), h.Today())
	if v.Used[2][b.ID] != .03 || v.Balances[2][b.ID] != .97 {
		t.Fatal(v)
	}
	act(StockAction{Kind: "assign", Outlet: out.ID, To: 1})
	m.StockQty = 3
	m.Recipe = nil
	if _, e = h.SaveMenuItem(ctx, m); e != nil {
		t.Fatal(e)
	}
	if _, e = h.VoidOrderLine(ctx, o.Ref, o.Lines[0].ID, by); e != nil {
		t.Fatal(e)
	}
	check(h, 10.075, 6, 2.875, 1.2)
	copy := newTestHotel(t, c)
	changes, e := h.ChangesAfter(ctx, 0, 1000)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = copy.ApplyChanges(ctx, changes); e != nil {
		t.Fatal(e)
	}
	check(copy, 10.075, 6, 2.875, 1.2)
	snap, seq, e := copy.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	restored := newTestHotel(t, c)
	if e = restored.Restore(ctx, snap, seq); e != nil {
		t.Fatal(e)
	}
	check(restored, 10.075, 6, 2.875, 1.2)
}

func TestDepartmentUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.db")
	db, e := store.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	old := fstest.MapFS{}
	all, _ := fs.Sub(migrationsFS, "migrations")
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0028" {
			b, _ := fs.ReadFile(all, n)
			old[n] = &fstest.MapFile{Data: b}
		}
	}
	if e = store.Migrate(db, old); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO stock_items(id,name,on_hand,updated_at) VALUES(1,'Soap',12.345,'x')"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	h, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	v, e := h.Departments(context.Background(), h.Today(), h.Today())
	if e != nil || v.Balances[1][1] != 12.345 {
		t.Fatal(v, e)
	}
}
