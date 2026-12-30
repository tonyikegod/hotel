package financeops

import (
	"math/big"
	"sort"
)

// AllocationShares divides one nonnegative expense using stable department
// IDs. Rounded cumulative targets avoid losing kobo or depending on map order.
func AllocationShares(kobo int64, weights map[string]int64) (map[string]int64, error) {
	if kobo < 0 || len(weights) == 0 {
		return nil, ErrInput
	}
	keys := make([]string, 0, len(weights))
	var total int64
	for id, weight := range weights {
		if id == "" || weight <= 0 {
			return nil, ErrInput
		}
		n, err := add(total, weight)
		if err != nil {
			return nil, err
		}
		total = n
		keys = append(keys, id)
	}
	sort.Strings(keys)
	out := make(map[string]int64, len(keys))
	var used, allocated int64
	for _, id := range keys {
		used += weights[id]
		target, err := ratio(kobo, used, total, false)
		if err != nil {
			return nil, err
		}
		out[id] = target - allocated
		allocated = target
	}
	return out, nil
}

// PeriodCharge previews one full period of straight-line depreciation.
// Inputs are the approved prospective carrying amount and remaining life
// at the start of a schedule revision. Partial months require a policy.
func PeriodCharge(carrying, residual, life, period int64) (int64, error) {
	if residual < 0 || residual > carrying || period < 1 || period > life {
		return 0, ErrInput
	}
	before, err := ratio(carrying-residual, period-1, life, false)
	if err != nil {
		return 0, err
	}
	after, err := ratio(carrying-residual, period, life, false)
	return after - before, err
}

// PayrollControl checks aggregate totals only. No staff identity or bank
// account belongs here. Advances are recoveries against a prior advance.
type PayrollControl struct {
	Gross, Net, Withheld, Advances int64
	EmployerCost, Liability        int64
}

func (p PayrollControl) Check() error {
	netAndTax, err := add(p.Net, p.Withheld)
	if err != nil {
		return err
	}
	gross, err := add(netAndTax, p.Advances)
	if err != nil {
		return err
	}
	liability, err := add(p.Withheld, p.EmployerCost)
	if err != nil {
		return err
	}
	if p.Gross != gross || p.Liability != liability || gross == 0 {
		return ErrReview
	}
	return nil
}

// Variance returns actual less budget in kobo and a signed fraction when
// the baseline is positive. A negative expense variance is favourable.
func Variance(actual, budget int64, expense bool) (delta int64, fraction *big.Rat, favourable bool, err error) {
	d := new(big.Int).Sub(big.NewInt(actual), big.NewInt(budget))
	if !d.IsInt64() {
		return 0, nil, false, ErrRange
	}
	if budget > 0 {
		fraction = new(big.Rat).SetFrac(d, big.NewInt(budget))
	}
	return d.Int64(), fraction, d.Sign() != 0 && (d.Sign() < 0) == expense, nil
}

// PropertyTotal contains one approved metric for a single reporting scope.
// The caller supplies an independently authorized list of expected members.
type PropertyTotal struct {
	Property, Period, Currency, Revision string
	Kobo                                 int64
	Available                            bool
}

type Subtotal struct {
	KnownKobo int64
	Included  int
	Missing   []string
}

// Combine rejects unexpected properties without exposing their identifiers.
// A zero Included count means no result. This is before eliminations.
func Combine(members []string, period, currency string, rows []PropertyTotal) (Subtotal, error) {
	if len(members) == 0 || period == "" || currency == "" {
		return Subtotal{}, ErrInput
	}
	expected := make(map[string]bool)
	for _, id := range members {
		if id == "" || expected[id] {
			return Subtotal{}, ErrInput
		}
		expected[id] = true
	}
	var out Subtotal
	var sum big.Int
	seen := make(map[string]bool)
	for _, r := range rows {
		if !expected[r.Property] || seen[r.Property] {
			return Subtotal{}, ErrConflict
		}
		seen[r.Property] = true
		if !r.Available {
			continue
		}
		if r.Period != period || r.Currency != currency || r.Revision == "" {
			return Subtotal{}, ErrReview
		}
		sum.Add(&sum, big.NewInt(r.Kobo))
		delete(expected, r.Property)
		out.Included++
	}
	if !sum.IsInt64() {
		return Subtotal{}, ErrRange
	}
	out.KnownKobo = sum.Int64()
	for _, id := range members {
		if expected[id] {
			out.Missing = append(out.Missing, id)
		}
	}
	return out, nil
}
