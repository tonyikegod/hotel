package financeops

import (
	"math"
	"math/rand"
	"strconv"
	"testing"
)

const day = "2026-12-01"

func TestOrderHistory(t *testing.T) {
	s := Scope{"property", "supplier", "po", "line", "rice", "bag"}
	o := Order{s, "maker", "checker", 10, 500}
	d := Delivery{s, "grn", day, 6, 2}
	b := Bill{s, "invoice", "AB 12", "grn", day, "2026-12-05", 4, 500, 2000}
	p := Allocation{s, "1", "invoice", "payment", "2026-12-06", 800}
	c := Allocation{s, "2", "invoice", "credit", "2026-12-10", 300}
	check := func(date string, want int64, late int) {
		t.Helper()
		r, err := ReviewOrder(o, date, []Delivery{d, d}, []Bill{b, b}, []Allocation{p, p, c})
		if err != nil || r.Outstanding != want || r.Backorder != 4 || r.Unbilled != 2 || len(r.Payables) != 1 || r.Payables[0].DaysOverdue != late {
			t.Fatal(r, err)
		}
	}
	check(day, 2000, 0)
	check("2026-12-07", 1200, 2)
	check("2026-12-10", 900, 5)
	for _, change := range []func(*Bill){
		func(x *Bill) { x.Property = "other" },
		func(x *Bill) { x.GRN = "missing" },
		func(x *Bill) { x.PriceKobo++ },
		func(x *Bill) { x.Units = 7 },
		func(x *Bill) { x.TotalKobo++ },
	} {
		x := b
		change(&x)
		if _, err := ReviewOrder(o, day, []Delivery{d}, []Bill{x}, nil); err == nil {
			t.Fatal(x)
		}
	}
	x := b
	x.Source, x.Reference, x.Units, x.TotalKobo = "other", " ab  12 ", 1, 500
	if _, err := ReviewOrder(o, day, []Delivery{d}, []Bill{b, x}, nil); err != ErrReview {
		t.Fatal("duplicate reference", err)
	}
	p.Kobo = 2001
	if _, err := ReviewOrder(o, p.Date, []Delivery{d}, []Bill{b}, []Allocation{p}); err != ErrReview {
		t.Fatal("overpayment", err)
	}
	o.Checker = o.Maker
	if _, err := ReviewOrder(o, day, nil, nil, nil); err != ErrReview {
		t.Fatal("self approval", err)
	}
}

func TestWeightedAverage(t *testing.T) {
	s, err := Open(day, map[string]Balance{"a": {}, "b": {}})
	if err != nil {
		t.Fatal(err)
	}
	apply := func(id, kind, store, dest string, units, cost int64) Result {
		t.Helper()
		m := Movement{id, day, "actor", "dept", kind, store, dest, units, cost}
		r, err := s.Apply(m)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := s.Apply(m); err != nil || again != r {
			t.Fatal("retry", err)
		}
		m.Units++
		if _, err := s.Apply(m); err != ErrConflict {
			t.Fatal("conflicting retry", err)
		}
		return r
	}
	apply("1", "receipt", "a", "", 10, 10001)
	apply("2", "receipt", "a", "", 20, 20002)
	sale := apply("3", "sale", "a", "", 10, 0)
	tr := apply("4", "transfer", "a", "b", 20, 0)
	waste := apply("5", "waste", "b", "", 20, 0)
	if sale.CarriedKobo != 10001 || tr.ToAfter.Kobo != 20002 || tr.After != (Balance{}) || waste.After != (Balance{}) || sale.CarriedKobo+waste.CarriedKobo != 30003 {
		t.Fatal(sale, tr, waste)
	}
	if _, err := s.Apply(Movement{"6", day, "actor", "dept", "sale", "a", "", 1, 0}); err != ErrReview {
		t.Fatal("negative stock", err)
	}
	if _, err := BaseUnits(1, 1, 3); err != ErrReview {
		t.Fatal("fraction", err)
	}
	if _, err := BaseUnits(math.MaxInt64, 2, 1); err != ErrRange {
		t.Fatal("overflow", err)
	}
	if n, err := BaseUnits(math.MaxInt64, math.MaxInt64, math.MaxInt64); err != nil || n != math.MaxInt64 {
		t.Fatal("wide product", n, err)
	}
}

func TestConservation(t *testing.T) {
	rng := rand.New(rand.NewSource(164))
	s, err := Open(day, map[string]Balance{"store": {}})
	if err != nil {
		t.Fatal(err)
	}
	var q, value int64
	for i := 0; i < 100000; i++ {
		m := Movement{strconv.Itoa(i), day, "actor", "dept", "receipt", "store", "", 1 + rng.Int63n(10), rng.Int63n(10001)}
		if q >= m.Units && rng.Intn(2) == 0 {
			m.Kind, m.ReceiptKobo = "sale", 0
			value -= (value*m.Units + q/2) / q
			q -= m.Units
		} else {
			q += m.Units
			value += m.ReceiptKobo
		}
		r, err := s.Apply(m)
		if err != nil || r.After != (Balance{q, value}) {
			t.Fatal(i, r, q, value, err)
		}
		if rng.Intn(10) == 0 {
			if again, err := s.Apply(m); again != r || err != nil {
				t.Fatal(i, err)
			}
		}
	}
}

func BenchmarkShadow(b *testing.B) {
	for _, size := range []int{100000, 1000000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				s, err := Open(day, map[string]Balance{"store": {}})
				if err != nil {
					b.Fatal(err)
				}
				for j := 0; j < size; j++ {
					if _, err := s.Apply(Movement{strconv.Itoa(j), day, "actor", "dept", "receipt", "store", "", 3, 100}); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
