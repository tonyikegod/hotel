package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"
)

func stockHotel(t *testing.T, names ...string) (*Hotel, *clock, []StockItem) {
	t.Helper()
	h, c, _ := creditHotel(t)
	var out []StockItem
	for _, n := range names {
		it, err := h.SaveStockItem(context.Background(), StockItem{Name: n, Unit: "bottle", Category: "Beer", Active: true})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, it)
	}
	if _, err := h.SaveStockPolicy(context.Background(), StockPolicy{Parts: map[string]string{" beer ": "alcohol"}, Bought: []string{"exp:food and drinks"}}, true, true, owner); err != nil {
		t.Fatal(err)
	}
	return h, c, out
}

func sign(t *testing.T, h *Hotel, lines ...StockOpeningLine) StockOpening {
	t.Helper()
	o, err := h.SaveStockOpening(context.Background(), lines, "From the bills", true, true, owner)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func value(t *testing.T, h *Hotel, from, to string) StockValue {
	t.Helper()
	sameWithoutNotes(t, h, from, min(to, addDays(h.Today(), 1)))
	v, err := h.StockValued(context.Background(), from, to)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// lastMove is the id of an item's latest movement.
func lastMove(t *testing.T, h *Hotel) (id int64) {
	t.Helper()
	if err := h.db.QueryRow(`SELECT MAX(id) FROM stock_journal`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Every figure here was worked out on paper.
func TestStockValueByHand(t *testing.T) {
	ctx := context.Background()
	h, c, it := stockHotel(t, "Star")
	star := it[0].ID
	move := func(kind string, qty float64) {
		t.Helper()
		_, err := h.MoveStock(ctx, star, kind, qty, "x", owner)
		must(t, err)
	}
	move("receive", 3)
	if v := value(t, h, "2026-12-01", "2027-01-01"); v.Starts != "" || len(v.Items) != 0 {
		t.Fatalf("a value before any count was signed: %+v", v)
	}
	sign(t, h, StockOpeningLine{Item: star, Units: 3_000, Kobo: 1000_00}) // 3 for ₦1,000
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:food and drinks", Lines: []PurchaseLine{{StockItemID: star, Qty: 7_000, PriceKobo: 333_33}}}, "", true, true, owner)
	must(t, err)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 3_500}}, "", owner) // 1,166.655 → 1,166.66
	must(t, err)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 3_500}}, "", owner) // together 2,333.31 → 1,166.65
	must(t, err)
	// 10 bottles, ₦3,333.31
	bar, err := h.SaveOutlet(ctx, Outlet{Name: "Pool bar", Active: true})
	must(t, err)
	outlets := []Outlet{bar}
	m, err := h.SaveMenuItem(ctx, MenuItem{OutletID: outlets[0].ID, Name: "Star", PriceKobo: 800_00, StockItemID: &star, StockQty: 1, Active: true})
	must(t, err)
	order, err := h.OpenOrder(ctx, outlets[0].ID, "T1", owner)
	must(t, err)
	// The bar sells from its own shelf: move it there first. It costs nothing.
	const dept = 2
	must(t, h.StockAction(ctx, StockAction{Kind: "assign", Outlet: bar.ID, To: dept}, owner))
	must(t, h.StockAction(ctx, StockAction{Kind: "transfer", Item: star, From: 1, To: dept, Qty: 5, Note: "Bar"}, owner))
	order, err = h.AddToOrder(ctx, order.Ref, m.ID, 3, "", owner) // 3 of 10: 999.993 → 999.99
	must(t, err)
	v := value(t, h, "2026-12-01", "2027-01-01")
	if len(v.Unvalued) != 0 || !v.Complete || len(v.Items) != 1 {
		t.Fatalf("%+v", v)
	}
	got := v.Total.StockFlow
	want := StockFlow{Opening: StockAmount{3_000, 1000_00}, Received: StockAmount{7_000, 2333_31}, Used: StockAmount{3_000, 999_99}, Closing: StockAmount{7_000, 2333_32}}
	if got != want {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// Dearer goods come, then the sale is cancelled: it comes back at what it
	// left with, ₦999.99, not at the new average.
	move("receive", 10)
	if v := value(t, h, "2026-12-01", "2027-01-01"); len(v.Unvalued) != 1 || v.Unvalued[0].Why != stockNoCost || v.Total.Closing.Kobo != 0 || v.Complete {
		t.Fatalf("a delivery without a cost: %+v", v)
	}
	if p, err := h.StockDeliveries(ctx, true, 1, 20); err != nil || p.Total != 1 || p.Items[0].Units != 10_000 {
		t.Fatalf("%v %+v", err, p)
	}
	must(t, h.SetStockCost(ctx, lastMove(t, h), 9000_00, "Bill 7", false, owner))
	if err := h.SetStockCost(ctx, lastMove(t, h), 1, "Bill 7", false, owner); CodeOf(err) != "bad_state" {
		t.Errorf("a second cost for one delivery: %v", err)
	}
	_, err = h.VoidOrderLine(ctx, order.Ref, order.Lines[0].ID, owner)
	must(t, err)
	v = value(t, h, "2026-12-01", "2027-01-01")
	if v.Total.Closing != (StockAmount{20_000, 12333_31}) || v.Total.Used != (StockAmount{}) || v.Total.Cost != 0 {
		t.Fatalf("%+v", v.Total)
	}
	// Broken, missing, found: 2 of 20 for 1,233.33; a count of 17 where 18 are:
	// 1 of 18 for 11,099.98/18 = 616.67; then 1 found of 17 for 10,483.31/17 = 616.67.
	must(t, h.StockAction(ctx, StockAction{Kind: "waste", Item: star, From: 1, Qty: 2, Note: "Fell"}, owner))
	left := func() float64 {
		tx, err := h.db.Begin()
		must(t, err)
		defer tx.Rollback()
		q, err := departmentLeft(tx, 1, star)
		must(t, err)
		return q
	}
	move("count", left()-1)
	move("count", left()+1)
	v = value(t, h, "2026-12-01", "2027-01-01")
	if v.Total.Wasted != (StockAmount{2_000, 1233_33}) || v.Total.Missing != (StockAmount{1_000, 616_67}) || v.Total.Found != (StockAmount{1_000, 616_67}) || v.Total.Closing != (StockAmount{18_000, 11099_98}) {
		t.Fatalf("%+v", v.Total)
	}
	// Sent back at the price it came for, and the last of it takes the rest.
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, -1_000}}, "Flat", owner) // 2,333.31 - 1,999.98
	must(t, err)
	v = value(t, h, "2026-12-01", "2027-01-01")
	if v.Total.SentBack != (StockAmount{1_000, 333_33}) || v.Total.Closing != (StockAmount{17_000, 10766_65}) {
		t.Fatalf("%+v", v.Total)
	}
	must(t, h.StockAction(ctx, StockAction{Kind: "waste", Item: star, From: dept, Qty: 5, Note: "Fell"}, owner))
	must(t, h.StockAction(ctx, StockAction{Kind: "waste", Item: star, From: 1, Qty: 12, Note: "Fell"}, owner))
	v = value(t, h, "2026-12-01", "2027-01-01")
	if v.Total.Closing != (StockAmount{}) || len(v.Unvalued) != 0 {
		t.Fatalf("something is left of nothing: %+v", v.Total)
	}
	// The next day starts from there, and yesterday is still what it was.
	c.advance(24 * time.Hour)
	if w := value(t, h, "2026-12-01", h.Today()); w.Total.StockFlow != v.Total.StockFlow {
		t.Errorf("yesterday changed: %+v", w.Total)
	}
	if w := value(t, h, h.Today(), addDays(h.Today(), 1)); len(w.Items) != 0 || len(w.Unvalued) != 0 {
		t.Errorf("an empty day: %+v", w)
	}
}

// Beside the books: goods bought count as a cost at once today; valued, only
// what was used does. Nothing in the books moves.
func TestStockValueBesideTheBooks(t *testing.T) {
	ctx := context.Background()
	h, _, it := stockHotel(t, "Gulder")
	id := it[0].ID
	h.MoveStock(ctx, id, "receive", 1, "", owner)
	sign(t, h, StockOpeningLine{Item: id, Units: 1_000, Kobo: 500_00})
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:food and drinks", Lines: []PurchaseLine{{StockItemID: id, Qty: 9_000, PriceKobo: 500_00}}}, "", true, true, owner)
	must(t, err)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 9_000}}, "", owner)
	must(t, err)
	if v := value(t, h, "2026-12-01", "2027-01-01"); v.NotBilled != 4500_00 || v.BooksKobo != 0 || v.OutsideStore != -4500_00 || v.ChangeKobo != 0 {
		t.Fatalf("came, not billed: %+v", v)
	}
	addDoc(t, h, NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-01", Kobo: 4500_00, Account: "exp:food and drinks", OrderID: o.ID}, Approve: true})
	must(t, h.StockAction(ctx, StockAction{Kind: "waste", Item: id, From: 1, Qty: 4, Note: "Fell"}, owner))
	before, err := h.Statements(ctx, "2026-12-01", "2027-01-01")
	must(t, err)
	v := value(t, h, "2026-12-01", "2027-01-01")
	if v.NotBilled != 0 || v.BooksKobo-v.ValuedKobo != v.ChangeKobo || v.BooksKobo != 4500_00 || v.ValuedKobo != 2000_00 || v.ChangeKobo != 2500_00 || v.OutsideStore != 0 {
		t.Fatalf("%+v", v)
	}
	var sum int64
	for _, l := range v.WouldBe {
		sum += l.Kobo
	}
	if sum != 0 || len(v.WouldBe) != 3 { // stock +2,500, losses +2,000, bought -4,500
		t.Errorf("the entry it would take: %+v", v.WouldBe)
	}
	after, err := h.Statements(ctx, "2026-12-01", "2027-01-01")
	must(t, err)
	if after.NetProfit != before.NetProfit || before.NetProfit.Kobo != -4500_00 {
		t.Errorf("the books moved: %+v %+v", before.NetProfit, after.NetProfit)
	}
	var n int
	must(t, h.db.QueryRow(`SELECT COUNT(*) FROM journals`).Scan(&n))
	if n != 0 {
		t.Errorf("%d journals written", n)
	}
}

func TestStockValueRefusals(t *testing.T) {
	ctx := context.Background()
	h, c, it := stockHotel(t, "A", "B", "C")
	a, b := it[0].ID, it[1].ID
	h.MoveStock(ctx, a, "receive", 2, "", owner)
	h.MoveStock(ctx, b, "receive", 1.5, "", owner)
	both := []StockOpeningLine{{Item: a, Units: 2_000, Kobo: 100}, {Item: b, Units: 1_500, Kobo: 0}}
	for what, lines := range map[string][]StockOpeningLine{
		"one left out":   both[:1],
		"another count":  {{Item: a, Units: 2_001, Kobo: 100}, both[1]},
		"below nothing":  {{Item: a, Units: 2_000, Kobo: -1}, both[1]},
		"too much":       {{Item: a, Units: 2_000, Kobo: math.MaxInt64}, both[1]},
		"twice":          {both[0], both[0], both[1]},
		"something gone": {both[0], both[1], {Item: it[2].ID, Units: 5, Kobo: 5}},
	} {
		if _, err := h.SaveStockOpening(ctx, lines, "x", true, true, owner); err == nil {
			t.Errorf("signed with %s", what)
		}
	}
	if _, err := h.SaveStockOpening(ctx, both, " ", true, true, owner); err == nil {
		t.Error("signed without saying where the costs come from")
	}
	// Two people: whoever wrote it can't approve it, and until then nothing starts.
	_, err := h.SaveLedgerSettings(ctx, LedgerSettings{TwoPeople: true, YearMonth: 1})
	must(t, err)
	o, err := h.SaveStockOpening(ctx, both, "x", true, true, owner)
	must(t, err)
	if o.Status != "waiting" || value(t, h, "2026-12-01", "2027-01-01").Starts != "" {
		t.Fatalf("%+v", o)
	}
	if _, err := h.EndStockOpening(ctx, o.ID, "", owner); CodeOf(err) != "not_allowed" {
		t.Errorf("approved their own: %v", err)
	}
	if o, err = h.EndStockOpening(ctx, o.ID, "", accountant); err != nil || o.Status != "approved" || len(o.Lines) != 2 {
		t.Fatal(o, err)
	}
	if _, err := h.EndStockOpening(ctx, o.ID, "", accountant); CodeOf(err) != "bad_state" {
		t.Errorf("approved twice: %v", err)
	}
	// Selling below nothing is named, not priced.
	h.write(ctx, func(tx *sql.Tx) error { return h.departmentMove(tx, h.now(), 1, a, -3, "sale", "x", "ORD-X", owner) })
	v := value(t, h, "2026-12-01", "2027-01-01")
	if len(v.Unvalued) != 1 || v.Unvalued[0].Why != stockShort || len(v.Items) != 1 {
		t.Fatalf("%+v", v)
	}
	// So is a count that moved without a movement.
	_, err = h.db.Exec(`UPDATE stock_items SET on_hand = 9 WHERE id = ?`, b)
	must(t, err)
	if v = value(t, h, "2026-12-01", "2027-01-01"); len(v.Unvalued) != 2 || v.Unvalued[1].Why != stockDiffers {
		t.Fatalf("%+v", v.Unvalued)
	}
	// A new count puts both right from that day on.
	c.advance(24 * time.Hour)
	h.MoveStock(ctx, a, "count", 1, "", owner)
	h.MoveStock(ctx, b, "count", 1, "", owner)
	o, err = h.SaveStockOpening(ctx, []StockOpeningLine{{Item: a, Units: 1_000, Kobo: 7}, {Item: b, Units: 1_000, Kobo: 8}}, "x", true, true, owner)
	must(t, err)
	_, err = h.EndStockOpening(ctx, o.ID, "", accountant)
	must(t, err)
	c.advance(24 * time.Hour)
	if v = value(t, h, h.Today(), addDays(h.Today(), 1)); len(v.Unvalued) != 0 || v.Total.Opening != (StockAmount{2_000, 15}) || v.Total.Closing.Kobo != 15 {
		t.Fatalf("%+v", v)
	}
	// Signed figures and costs can't be changed underneath.
	for _, q := range []string{`UPDATE stock_opening_lines SET kobo = 1`, `UPDATE stock_costs SET kobo = kobo + 1`} {
		if q[7:18] == "stock_costs" {
			h.MoveStock(ctx, a, "receive", 1, "", owner)
			must(t, h.SetStockCost(ctx, lastMove(t, h), 5, "x", false, owner))
		}
		if _, err := h.db.Exec(q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
	// Taken back and typed again.
	must(t, h.SetStockCost(ctx, lastMove(t, h), 0, "wrong bill", true, owner))
	must(t, h.SetStockCost(ctx, lastMove(t, h), 6, "right bill", false, owner))
	if v = value(t, h, h.Today(), addDays(h.Today(), 1)); v.Total.Received.Kobo != 6 {
		t.Errorf("%+v", v.Total)
	}
}

// oracle is a second, slower way to the same figures: exact fractions, one
// movement at a time as the test makes them, sharing no code with the answer.
type oracle struct {
	units, kobo *big.Int
	sales       map[string]*oracleSale
	in, back    int64
	used, lost  int64
}
type oracleSale struct{ units, kobo, returned, returnedKobo *big.Int }

func newOracle() *oracle {
	return &oracle{units: new(big.Int), kobo: new(big.Int), sales: map[string]*oracleSale{}}
}

func nearest(a, b, d *big.Int) *big.Int { // a*b/d, halves up
	x := new(big.Int).Mul(a, b)
	x.Mul(x, big.NewInt(2)).Add(x, d)
	return x.Div(x, new(big.Int).Mul(d, big.NewInt(2)))
}

func (o *oracle) out(n int64) int64 {
	k := nearest(o.kobo, big.NewInt(n), o.units)
	o.units.Sub(o.units, big.NewInt(n))
	o.kobo.Sub(o.kobo, k)
	return k.Int64()
}
func (o *oracle) come(n, k int64) {
	o.units.Add(o.units, big.NewInt(n))
	o.kobo.Add(o.kobo, big.NewInt(k))
}

// Four months of trade at random, checked every day against the oracle, with
// the sums between days, the parts, the copy on the internet and a restored
// computer.
func TestStockValueAgainstAnotherWay(t *testing.T) {
	days := 120
	if testing.Short() {
		days = 30
	}
	for seed := uint64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			ctx := context.Background()
			r := rand.New(rand.NewPCG(seed, 225))
			h, c, it := stockHotel(t, "Star", "Rice", "Gin", "Soap")
			var lines []StockOpeningLine
			world := map[int64]*oracle{}
			for _, s := range it {
				n := 1 + r.Int64N(20_000)
				if _, err := h.MoveStock(ctx, s.ID, "receive", float64(n)/1000, "", owner); err != nil {
					t.Fatal(err)
				}
				k := r.Int64N(900_000_00)
				lines = append(lines, StockOpeningLine{Item: s.ID, Units: n, Kobo: k})
				world[s.ID] = newOracle()
				world[s.ID].come(n, k)
			}
			sign(t, h, lines...)
			start := h.Today()
			depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
			type sold struct {
				ref   string
				item  int64
				units int64
			}
			var open []sold
			steps, serial := 0, 0
			put := func(dept, item int64, n int64, kind, ref string) {
				must(t, h.write(ctx, func(tx *sql.Tx) error {
					return h.departmentMove(tx, h.now(), dept, item, float64(n)/1000, kind, "x", ref, owner)
				}))
			}
			type total struct{ in, back, used, lost, held int64 }
			sum := func() (s total) {
				for _, o := range world {
					s.in, s.back, s.used, s.lost, s.held = s.in+o.in, s.back+o.back, s.used+o.used, s.lost+o.lost, s.held+o.kobo.Int64()
				}
				return s
			}
			prev := sum()
			for range days {
				for range 1 + r.IntN(8) {
					steps++
					s := it[r.IntN(len(it))].ID
					o := world[s]
					have := o.units.Int64()
					switch k := r.IntN(10); {
					case k < 2 || have == 0: // a delivery, typed cost
						n, cost := 1+r.Int64N(30_000), r.Int64N(2_000_000_00)
						_, err := h.MoveStock(ctx, s, "receive", float64(n)/1000, "", owner)
						must(t, err)
						must(t, h.SetStockCost(ctx, lastMove(t, h), cost, "bill", false, owner))
						o.come(n, cost)
						o.in += cost
					case k == 2: // an order in two deliveries, and part of it sent back
						n, price := 3+r.Int64N(9_000), 1+r.Int64N(50_000_00)
						p, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:food and drinks", Lines: []PurchaseLine{{StockItemID: s, Qty: n, PriceKobo: price}}}, "", true, true, owner)
						must(t, err)
						worth := func(q int64) int64 {
							return nearest(big.NewInt(q), big.NewInt(price), big.NewInt(1000)).Int64()
						}
						first, away := 1+r.Int64N(n-1), 1+r.Int64N(n/2)
						for _, q := range []int64{first, n - first, -away} {
							_, err = h.ReceiveGoods(ctx, p.ID, []GoodsCame{{p.Lines[0].ID, q}}, "why", owner)
							must(t, err)
						}
						o.come(first, worth(first))
						o.come(n-first, worth(n)-worth(first))
						o.in += worth(n)
						back := worth(n) - worth(n-away)
						o.back += back
						o.come(-away, -back)
						if o.kobo.Sign() < 0 {
							o.used += o.kobo.Int64()
							o.kobo.SetInt64(0)
						}
					case k < 7: // a sale
						n := 1 + r.Int64N(have)
						serial++
						ref := fmt.Sprintf("ORD-%d", serial)
						put(1+r.Int64N(1), s, -n, "sale", ref)
						cost := o.out(n)
						o.used += cost
						o.sales[ref] = &oracleSale{big.NewInt(n), big.NewInt(cost), new(big.Int), new(big.Int)}
						open = append(open, sold{ref, s, n})
						if len(open) > 5 {
							open = open[1:]
						}
					case k == 7 && len(open) > 0: // part of a sale cancelled, in steps
						i := r.IntN(len(open))
						x := &open[i]
						n := 1 + r.Int64N(x.units)
						put(1, x.item, n, "sale_void", x.ref)
						w := world[x.item]
						q := w.sales[x.ref]
						q.returned.Add(q.returned, big.NewInt(n))
						all := nearest(q.kobo, q.returned, q.units)
						k := new(big.Int).Sub(all, q.returnedKobo).Int64()
						q.returnedKobo = all
						w.come(n, k)
						w.used -= k
						if x.units -= n; x.units == 0 {
							open = append(open[:i], open[i+1:]...)
						}
					case k == 8: // broken
						n := 1 + r.Int64N(have)
						put(1, s, -n, "waste", "")
						o.lost += o.out(n)
					default: // a count
						n := r.Int64N(have + min(have, 3_000) + 1)
						_, err := h.MoveStock(ctx, s, "count", float64(n)/1000, "", owner)
						must(t, err)
						if n < have {
							o.lost += o.out(have - n)
						} else if n > have {
							k := nearest(o.kobo, big.NewInt(n-have), o.units).Int64()
							o.come(n-have, k)
							o.lost -= k
						}
					}
				}
				v := value(t, h, h.Today(), addDays(h.Today(), 1))
				now := sum()
				if len(v.Unvalued) != 0 {
					t.Fatalf("%s: %+v", h.Today(), v.Unvalued)
				}
				got := total{v.Total.Received.Kobo, v.Total.SentBack.Kobo, v.Total.Used.Kobo, v.Total.Wasted.Kobo + v.Total.Missing.Kobo - v.Total.Found.Kobo, v.Total.Closing.Kobo}
				want := total{now.in - prev.in, now.back - prev.back, now.used - prev.used, now.lost - prev.lost, now.held}
				if h.Today() != start && got != want {
					t.Fatalf("%s:\ngot  %+v\nwant %+v", h.Today(), got, want)
				}
				prev = now
				c.advance(24 * time.Hour)
			}
			all := value(t, h, start, addDays(h.Today(), 1))
			if now := sum(); all.Total.Closing.Kobo != now.held || all.Total.Used.Kobo != now.used || all.Total.Received.Kobo != now.in {
				t.Fatalf("the whole time: %+v %+v", all.Total, now)
			}
			t.Logf("%d movements of stock over %d days", steps, days)

			// The copy on the internet and a restored computer say the same.
			copyOf, restored := newTestHotel(t, c), newTestHotel(t, c)
			var after int64
			for {
				list, err := h.ChangesAfter(ctx, after, 500)
				must(t, err)
				if len(list) == 0 {
					break
				}
				after, err = copyOf.ApplyChanges(ctx, list)
				must(t, err)
				_, err = copyOf.ApplyChanges(ctx, list) // told twice
				must(t, err)
			}
			rows, last, err := h.Snapshot(ctx)
			must(t, err)
			must(t, restored.Restore(ctx, rows, last))
			for name, x := range map[string]*Hotel{"copy": copyOf, "restored": restored} {
				if w := value(t, x, start, addDays(h.Today(), 1)); fmt.Sprintf("%+v", w.Total) != fmt.Sprintf("%+v", all.Total) || len(w.Unvalued) != 0 {
					t.Errorf("%s: %+v %+v", name, w.Total, w.Unvalued)
				}
			}
		})
	}
}

// Many tills at once: nothing is lost or counted twice.
func TestStockValueManyAtOnce(t *testing.T) {
	ctx := context.Background()
	h, _, it := stockHotel(t, "Star")
	id := it[0].ID
	h.MoveStock(ctx, id, "receive", 100, "", owner)
	sign(t, h, StockOpeningLine{Item: id, Units: 100_000, Kobo: 777_77})
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ref := fmt.Sprint("ORD-", i)
			h.write(ctx, func(tx *sql.Tx) error { return h.departmentMove(tx, h.now(), 1, id, -1.25, "sale", "x", ref, owner) })
			if i%2 == 0 {
				h.write(ctx, func(tx *sql.Tx) error {
					return h.departmentMove(tx, h.now(), 1, id, 1.25, "sale_void", "x", ref, owner)
				})
			}
			if _, err := h.StockValued(ctx, "2026-12-01", "2027-01-01"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	v := value(t, h, "2026-12-01", "2027-01-01")
	if v.Total.Closing.Units != 75_000 || v.Total.Closing.Kobo+v.Total.Cost != 777_77 || len(v.Unvalued) != 0 {
		t.Fatalf("%+v %+v", v.Total, v.Unvalued)
	}
	// One delivery, many people typing its cost: one is kept.
	h.MoveStock(ctx, id, "receive", 1, "", owner)
	move, kept := lastMove(t, h), make(chan error, 20)
	for range 20 {
		go func() { kept <- h.SetStockCost(ctx, move, 10, "bill", false, owner) }()
	}
	n := 0
	for range 20 {
		if <-kept == nil {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d costs kept for one delivery", n)
	}
}

func TestPortion(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		d := 1 + r.Int64N(math.MaxInt64/4)
		b, a := r.Int64N(d)+1, r.Int64N(maxStockKobo)
		if got, want := portion(a, b, d), nearest(big.NewInt(a), big.NewInt(b), big.NewInt(d)).Int64(); b < d && got != want {
			t.Fatalf("%d*%d/%d: %d, want %d", a, b, d, got, want)
		}
	}
	for range 5000 {
		w := make([]int64, 1+r.IntN(8))
		for i := range w {
			w[i] = r.Int64N(1e13)
		}
		w[0]++
		k := r.Int64N(2e15) - 1e15
		var sum int64
		for i, p := range share(k, w) {
			sum += p
			if w[i] == 0 && p != 0 {
				t.Fatal("given to nobody")
			}
		}
		if sum != k {
			t.Fatalf("shares of %d add up to %d", k, sum)
		}
	}
	if strings.Contains(fmt.Sprint(share(10, []int64{1, 1, 1})), "3 3 3") {
		t.Error("a kobo was lost")
	}
}

// A delivery and its bill fall on different days: each cutoff shows what
// stood then, and a credit note or goods sent back meet it.
func TestUnbilledAtEachCutoff(t *testing.T) {
	ctx := context.Background()
	h, c, _ := creditHotel(t)
	depot := party(t, h, Party{Kind: "supplier", Name: "Depot"})
	o, err := h.OrderGoods(ctx, Purchase{PartyID: depot.ID, Account: "exp:diesel", Lines: []PurchaseLine{{Name: "Diesel", Unit: "l", Qty: 100_000, PriceKobo: 1_200_00}, {Name: "Oil", Qty: 1_000, PriceKobo: 5_000_00}}}, "", true, true, owner)
	must(t, err)
	at := func(day string, notBilled, notCome, coming int64) {
		t.Helper()
		u, err := h.Unbilled(ctx, day)
		must(t, err)
		if u.NotBilled != notBilled || u.NotCome != notCome || u.OrderedYet != coming {
			t.Errorf("%s: %+v", day, u)
		}
	}
	at("2026-12-01", 0, 0, 125_000_00)
	c.advance(24 * time.Hour)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, 60_000}}, "", owner)
	must(t, err)
	c.advance(24 * time.Hour)
	bill := NewPartyDoc{PartyDoc: PartyDoc{PartyID: depot.ID, Kind: "bill", Date: "2026-12-03", Kobo: 72_000_00, Account: "exp:diesel", OrderID: o.ID}}
	addDoc(t, h, bill)
	c.advance(24 * time.Hour)
	_, err = h.ReceiveGoods(ctx, o.ID, []GoodsCame{{o.Lines[0].ID, -10_000}}, "Water in it", owner)
	must(t, err)
	at("2026-12-01", 0, 0, 125_000_00) // what is still to come is always counted up to that day
	at("2026-12-02", 72_000_00, 0, 53_000_00)
	at("2026-12-03", 0, 0, 53_000_00)
	at("2026-12-04", 0, 12_000_00, 65_000_00) // billed for what went back
	bill.Kind, bill.Kobo, bill.Date, bill.Memo = "credit", 12_000_00, "2026-12-04", "Returned"
	addDoc(t, h, bill)
	at("2026-12-04", 0, 0, 65_000_00)
	_, err = h.EndPurchase(ctx, o.ID, "No more", owner)
	must(t, err)
	at("2026-12-04", 0, 0, 0)
	if _, err := h.Unbilled(ctx, "2026-12-05"); err == nil {
		t.Error("a day to come")
	}
}

// Three bottles that cost 100 kobo together come back one at a time: 33, 34
// and 33, never 99. What the outlet used falls with them, and an older order
// line, from before recipes, gives its goods back the same way.
func TestGivenBackInSteps(t *testing.T) {
	ctx := context.Background()
	h, _, it := stockHotel(t, "Star")
	star := it[0].ID
	h.MoveStock(ctx, star, "receive", 3, "", owner)
	sign(t, h, StockOpeningLine{Item: star, Units: 3_000, Kobo: 100})
	bar, err := h.SaveOutlet(ctx, Outlet{Name: "Bar", Active: true})
	must(t, err)
	m, err := h.SaveMenuItem(ctx, MenuItem{OutletID: bar.ID, Name: "Star", PriceKobo: 1000_00, StockItemID: &star, StockQty: 1, Active: true})
	must(t, err)
	o, err := h.OpenOrder(ctx, bar.ID, "T1", owner)
	must(t, err)
	for i := range 3 {
		o, err = h.AddToOrder(ctx, o.Ref, m.ID, 1, fmt.Sprint("glass ", i), owner)
		must(t, err)
	}
	if len(o.Lines) != 3 {
		t.Fatalf("%+v", o.Lines)
	}
	_, err = h.db.Exec(`UPDATE order_lines SET ingredients = '' WHERE id = ?`, o.Lines[1].ID)
	must(t, err)
	for i, want := range []int64{33, 67, 100} {
		_, err = h.VoidOrderLine(ctx, o.Ref, o.Lines[i].ID, owner)
		must(t, err)
		v := value(t, h, "2026-12-01", "2027-01-01")
		var used int64
		if len(v.Outlets) > 0 {
			used = v.Outlets[0].CostKobo
		}
		if len(v.Unvalued) != 0 || v.Total.Closing.Kobo != want || used != 100-want {
			t.Fatalf("%d back: holds %d, want %d; the bar used %d; %+v", i+1, v.Total.Closing.Kobo, want, used, v.Unvalued)
		}
	}
	// One sale of three, given back in steps by hand.
	must(t, h.write(ctx, func(tx *sql.Tx) error { return h.departmentMove(tx, h.now(), 1, star, -3, "sale", "x", "ORD-S", owner) }))
	for _, want := range []int64{33, 67, 100} {
		must(t, h.write(ctx, func(tx *sql.Tx) error {
			return h.departmentMove(tx, h.now(), 1, star, 1, "sale_void", "x", "ORD-S", owner)
		}))
		if v := value(t, h, "2026-12-01", "2027-01-01"); v.Total.Closing.Kobo != want {
			t.Fatalf("holds %d, want %d", v.Total.Closing.Kobo, want)
		}
	}
}
