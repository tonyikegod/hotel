package financeops

import (
	"math"
	"testing"
)

func TestAnalyticalControls(t *testing.T) {
	shares, err := AllocationShares(10001, map[string]int64{"rooms": 1, "bar": 1, "unallocated": 1})
	if err != nil || shares["bar"] != 3334 || shares["rooms"] != 3333 || shares["unallocated"] != 3334 {
		t.Fatal(shares, err)
	}
	var charged int64
	for month := int64(1); month <= 12; month++ {
		k, err := PeriodCharge(10001, 1000, 12, month)
		if err != nil || k < 750 || k > 751 {
			t.Fatal(month, k, err)
		}
		charged += k
	}
	if charged != 9001 {
		t.Fatal(charged)
	}
	p := PayrollControl{10000, 8000, 1500, 500, 100, 1600}
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	p.Net++
	if p.Check() != ErrReview {
		t.Fatal("unbalanced payroll")
	}
	if delta, f, good, err := Variance(80, 100, true); err != nil || delta != -20 || f == nil || f.String() != "-1/5" || !good {
		t.Fatal(delta, f, good, err)
	}
	if _, f, _, err := Variance(100, 0, false); err != nil || f != nil {
		t.Fatal("undefined percentage", f, err)
	}
	if _, _, _, err := Variance(math.MinInt64, 1, true); err != ErrRange {
		t.Fatal("overflow", err)
	}
}

func TestIncompleteGroup(t *testing.T) {
	list := []string{"a", "b", "c"}
	r := PropertyTotal{"a", "period", "NGN", "v1", -100, true}
	off := PropertyTotal{Property: "b", Kobo: 123}
	out, err := Combine(list, "period", "NGN", []PropertyTotal{off, r})
	if err != nil || out.KnownKobo != -100 || out.Included != 1 || len(out.Missing) != 2 || out.Missing[0] != "b" || out.Missing[1] != "c" {
		t.Fatal(out, err)
	}
	for _, other := range []PropertyTotal{
		r,
		{"revoked", "period", "NGN", "v2", 200, true},
		{"b", "previous", "NGN", "v2", 200, true},
		{"b", "period", "USD", "v2", 200, true},
	} {
		if _, err := Combine(list, "period", "NGN", []PropertyTotal{r, other}); err == nil {
			t.Fatal(other)
		}
	}
}

func BenchmarkFullMonth(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for j := int64(0); j < 10000; j++ {
			if _, err := PeriodCharge(500000+j, 100, 60, 4); err != nil {
				b.Fatal(err)
			}
		}
	}
}
