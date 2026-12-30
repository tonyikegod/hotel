package guide

import (
	"math"
	"testing"
)

// Checked against SciPy (scipy.stats.beta.ppf), 30 Dec 2026.
func TestClopperPearsonAgainstReference(t *testing.T) {
	for _, c := range []struct {
		k, n         int
		lower, upper float64
	}{
		{8, 10, 0.4930986989367976, 0.9632285621125349},
		{299, 299, 0.9900308532071007, 1},
		{298, 299, 0.9842332168723886, 0.9998284652342135},
		{470, 473, 0.9836897006571582, 0.9982690994834004},
		{990, 1000, 0.9830968248794375, 0.9945648598552932},
		{1, 20, 0.0025613787765302806, 0.21610616420684736},
		{195, 200, 0.9481566608797095, 0.9900987557828924},
	} {
		lo, hi := LowerBound(c.k, c.n, .95), UpperBound(c.k, c.n, .95)
		if math.Abs(lo-c.lower) > 1e-9 || math.Abs(hi-c.upper) > 1e-9 {
			t.Errorf("%d of %d: [%.10f, %.10f], want [%.10f, %.10f]", c.k, c.n, lo, hi, c.lower, c.upper)
		}
	}
	if LowerBound(0, 10, .95) != 0 || LowerBound(5, 0, .95) != 0 {
		t.Error("no successes or no trials")
	}
	// 200 of 200 right is not enough to say 99%; 299 of 299 is the least.
	if LowerBound(200, 200, .95) >= .99 {
		t.Error("200 of 200 must not prove 99%")
	}
	for f, want := range map[int]int{0: 299, 1: 473, 2: 628, 3: 773, 5: 1049} {
		if got := MinAuditForTarget(.99, .95, f); got != want {
			t.Errorf("%d failures: %d pins needed, want %d", f, got, want)
		}
	}
}
