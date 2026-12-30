package report

import (
	"math"
	"testing"
)

func amount(v int64) *int64 { return &v }

func window() Period {
	return Period{"a", "2026-12-01", "2027-01-01", "Africa/Lagos", "fixture-v1"}
}

const observed = "2026-12-01T00:00:00+01:00"

func TestSameScope(t *testing.T) {
	f := Financial{window(), "books", "closed", amount(10001), amount(14001), amount(15000)}
	n := Nights{window(), "rooms", amount(2), amount(3)}
	r, err := Measure(f, n)
	if err != nil || r.ADR.String() != "10001/2" || r.Occupancy.String() != "2/3" || r.RevPAR.String() != "10001/3" || r.TRevPAR.String() != "4667/1" || r.GOPPAR.String() != "-333/1" {
		t.Fatal(r, err)
	}
	n.Sold, n.Available, f.ExpenseKobo = amount(0), amount(0), nil
	r, err = Measure(f, n)
	if err != nil || r.ADR != nil || r.Occupancy != nil || r.RevPAR != nil || r.TRevPAR != nil || r.GOPKobo != nil || r.GOPPAR != nil {
		t.Fatal(r, err)
	}
	for _, change := range []func(*Nights){
		func(x *Nights) { x.Property = "b" },
		func(x *Nights) { x.Zone = "UTC" },
		func(x *Nights) { x.To = "2027-02-01" },
		func(x *Nights) { x.Policy = "revised" },
	} {
		x := n
		change(&x)
		if _, err := Measure(f, x); err != ErrScope {
			t.Fatal(x, err)
		}
	}
	f.RevenueKobo, f.ExpenseKobo = amount(math.MaxInt64), amount(-1)
	if _, err := Measure(f, n); err != ErrAmount {
		t.Fatal(err)
	}
}

func TestProjectedCash(t *testing.T) {
	s := Scenario{window(), "base", "v1", observed, amount(1000), true}
	a := CashItem{"a", "due", "2026-12-12", "1", false, amount(-400)}
	b := CashItem{"a", "reservation", "2026-12-15", "1", true, amount(501)}
	p, err := Forecast(s, []CashItem{b, a, b})
	if err != nil || len(p.Days) != 2 || *p.Days[0].ProjectedCloseKobo != 600 || *p.EndKobo != 1101 || p.Days[1].KnownEstimatedKobo != 501 {
		t.Fatal(p, err)
	}
	unknown := CashItem{"a", "missing", "2026-12-14", "1", false, nil}
	p, err = Forecast(s, []CashItem{b, unknown, a})
	if err != nil || p.EndKobo != nil || !p.Days[1].HasUnknown || p.Days[2].ProjectedCloseKobo != nil || len(p.UnknownSources) != 1 {
		t.Fatal(p, err)
	}
	x := a
	x.Kobo = amount(-399)
	if _, err := Forecast(s, []CashItem{a, x}); err != ErrSource {
		t.Fatal(err)
	}
	x.Date = s.To
	if _, err := Forecast(s, []CashItem{x}); err != ErrScope {
		t.Fatal(err)
	}
	s.Complete = false
	if p, err := Forecast(s, []CashItem{a}); err != nil || p.EndKobo != nil {
		t.Fatal(p, err)
	}
}

func TestReview(t *testing.T) {
	rule := Rule{"a", "stock-adjustment", "v1", "review", 1000}
	e := Evidence{"a", rule.Kind, "count", "1", observed, 999}
	if f, err := Evaluate(rule, e); err != nil || f != nil {
		t.Fatal(f, err)
	}
	e.MagnitudeKobo++
	f, err := Evaluate(rule, e)
	if err != nil || f == nil {
		t.Fatal(err)
	}
	retry, err := Evaluate(rule, e)
	if err != nil || *retry != *f {
		t.Fatal("unstable evidence", err)
	}
	d := Decision{f.Key, "reviewer", observed, "dismiss", "Verified physical count", 1}
	h, err := f.Review(nil, d)
	if err != nil || len(h) != 1 {
		t.Fatal(h, err)
	}
	if _, err := f.Review(h, d); err != ErrVersion {
		t.Fatal(err)
	}
	d.Action, d.Version, d.Reason = "reopen", 2, "New delivery evidence"
	next, err := f.Review(h, d)
	if err != nil || len(next) != 2 || h[0].Action != "dismiss" || len(h) != 1 {
		t.Fatal(next, err)
	}
}

func BenchmarkPipeline(b *testing.B) {
	f := Financial{window(), "books", "open", amount(10001), amount(14001), amount(15000)}
	n := Nights{window(), "rooms", amount(2), amount(3)}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for j := 0; j < 50000; j++ {
			if _, err := Measure(f, n); err != nil {
				b.Fatal(err)
			}
		}
	}
}
