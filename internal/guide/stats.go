package guide

// Exact binomial (Clopper–Pearson) bounds, for saying how sure an audit is.
// "99% of exact pins are right" may only be said when the one-sided lower
// bound at 95% confidence, from an independent probability sample, is at
// least 0.99. With no failures that needs 299 audited pins; every failure
// needs more (MinAuditForTarget).

import "math"

// LowerBound is the one-sided Clopper–Pearson lower bound for k successes in
// n trials at the given confidence (e.g. 0.95). 0 when k is 0 or n is 0.
func LowerBound(k, n int, confidence float64) float64 {
	if n <= 0 || k <= 0 {
		return 0
	}
	if k > n {
		k = n
	}
	alpha := 1 - confidence
	if k == n {
		return math.Pow(alpha, 1/float64(n))
	}
	// the p where P(X >= k | p) = alpha, i.e. I_p(k, n-k+1) = alpha
	return invBeta(alpha, float64(k), float64(n-k+1))
}

// UpperBound is the one-sided Clopper–Pearson upper bound. 1 when k is n.
func UpperBound(k, n int, confidence float64) float64 {
	if n <= 0 || k >= n {
		return 1
	}
	if k < 0 {
		k = 0
	}
	return 1 - LowerBound(n-k, n, confidence)
}

// MinAuditForTarget is the smallest sample that can show the target (e.g.
// 0.99) at the confidence (0.95) when failures pins are wrong.
func MinAuditForTarget(target, confidence float64, failures int) int {
	for n := failures + 1; n < 1_000_000; n++ {
		if LowerBound(n-failures, n, confidence) >= target {
			return n
		}
	}
	return -1
}

// invBeta finds x with I_x(a, b) = y by bisection; I is increasing in x.
func invBeta(y, a, b float64) float64 {
	lo, hi := 0.0, 1.0
	for i := 0; i < 200; i++ {
		mid := (lo + hi) / 2
		if regIncBeta(mid, a, b) < y {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

// regIncBeta is the regularised incomplete beta function I_x(a, b), by the
// continued fraction (Numerical Recipes, betacf).
func regIncBeta(x, a, b float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	la, _ := math.Lgamma(a + b)
	lb, _ := math.Lgamma(a)
	lc, _ := math.Lgamma(b)
	front := math.Exp(la - lb - lc + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		return front * betaCF(x, a, b) / a
	}
	return 1 - front*betaCF(1-x, b, a)/b
}

func betaCF(x, a, b float64) float64 {
	const tiny = 1e-300
	qab, qap, qam := a+b, a+1, a-1
	c, d := 1.0, 1-qab*x/qap
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	for m := 1; m <= 500; m++ {
		fm := float64(m)
		aa := fm * (b - fm) * x / ((qam + 2*fm) * (a + 2*fm))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		h *= d * c
		aa = -(a + fm) * (qab + fm) * x / ((a + 2*fm) * (qap + 2*fm))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < 3e-15 {
			break
		}
	}
	return h
}
