package financeops

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"
	"time"
)

func stockFixture() (StockPeriod, []StockEvidence) {
	w, _ := procurementFixture()
	old, gl := int64(900), int64(1001)
	p := StockPeriod{w, "rice", "gram", map[string]Balance{"store": {3, 101}, "bar": {}}, &old, &gl}
	ev := func(id, kind string, n, k int64) StockEvidence {
		return StockEvidence{Movement: Movement{id, w.AsOf, "user", "food", kind, "store", "", n, k}, Property: w.Property, Policy: w.Policy, Item: p.Item, Unit: p.Unit, Checker: "chief", Reason: "count"}
	}
	split := ev("x", "transfer", 2, 0)
	split.Destination = "bar"
	a, b := ev("a", "return", 1, 0), ev("b", "return", 2, 0)
	a.Original = "sale"
	b.Original = "sale"
	return p, []StockEvidence{ev("sale", "sale", 3, 0), ev("batch", "receipt", 3, 900), a, b, b, split}
}
func TestReturnOriginalCost(t *testing.T) {
	p, e := stockFixture()
	r, err := ReviewCost(t.Context(), p, e)
	if err != nil || r.Events[2].CarriedKobo != 34 || r.Events[3].CarriedKobo != 67 || len(r.Events) != 5 || r.Stores["bar"].Kobo != 334 || *r.Difference != 0 || *r.ExpenseDifference != -900 || r.Consumed != (Balance{}) {
		t.Fatal(r, err)
	}
	for _, bad := range []func(*StockEvidence){
		func(x *StockEvidence) { x.Checker = x.Actor }, func(x *StockEvidence) { x.Property = "foreign" }, func(x *StockEvidence) { x.Policy = "old" }, func(x *StockEvidence) { x.Date = p.ClosedThrough }, func(x *StockEvidence) { x.Units = 4 }, func(x *StockEvidence) { x.Original = "batch" }, func(x *StockEvidence) { x.Store = "bar" }, func(x *StockEvidence) { x.Source = "sale" },
	} {
		v := slices.Clone(e)
		bad(&v[2])
		if s, err := ReviewCost(t.Context(), p, v); err == nil || s.Stores != nil {
			t.Fatal("invalid movement survived")
		}
	}
	for _, kind := range []string{"loss", "waste", "gain"} {
		x := e[0]
		x.Kind = kind
		x.Units = 1
		if kind == "gain" {
			x.ReceiptKobo = 10
		}
		r, err = ReviewCost(t.Context(), p, []StockEvidence{x})
		if err != nil || kind != "gain" && r.Closing.Kobo != 67 || kind == "gain" && r.Closing.Kobo != 111 {
			t.Fatal(kind, r, err)
		}
	}
	p.Opening["store"] = Balance{math.MaxInt64, math.MaxInt64}
	if _, err := ReviewCost(t.Context(), p, e[1:2]); err != ErrRange {
		t.Fatal(err)
	}
}
func BenchmarkCostWindows(b *testing.B) {
	// Disjoint, preordered sources in immutable 1000-row windows. No on-disk
	// checkpoint or durable deduplication is simulated by this CPU benchmark.
	for _, n := range []int{10000, 100000, 1000000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			p, e := stockFixture()
			p.ExpensedPurchases = nil
			p.Control = nil
			chunk := make([]StockEvidence, 1000)
			samples := []int64{}
			b.ReportAllocs()
			for run := 0; run < b.N; run++ {
				p.Opening = map[string]Balance{"store": {}}
				for offset := 0; offset < n; offset += len(chunk) {
					for j := range chunk {
						chunk[j] = e[1]
						chunk[j].Source = strconv.Itoa(offset + j)
					}
					start := time.Now()
					r, err := ReviewCost(context.Background(), p, chunk)
					if err != nil {
						b.Fatal(err)
					}
					if len(samples) < 10000 {
						samples = append(samples, time.Since(start).Microseconds())
					}
					p.Opening = r.Stores
				}
				if p.Opening["store"].Kobo != int64(n)*900 {
					b.Fatal(p.Opening)
				}
			}
			b.StopTimer()
			slices.Sort(samples)
			for _, q := range []int{50, 95, 99} {
				b.ReportMetric(float64(samples[(q*len(samples)-1)/100]), fmt.Sprintf("p%d-us/window", q))
			}
		})
	}
}
