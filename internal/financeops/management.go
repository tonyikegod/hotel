package financeops

import (
	"math/big"
	"sort"
	"time"
)

// Asset covers one reviewed schedule. No partial-month convention is
// assumed. FirstPeriod must be an explicit first-of-month schedule date.
type Asset struct {
	Property, ID, Category, Location, Acquired, Source, FirstPeriod, Maker, Checker string
	Cost, Residual, Months                                                          int64
}
type AssetChange struct {
	Property, AssetID, ID, Date, Kind, Location, Maker, Checker, Reason string
	Kobo                                                                int64
}
type AssetDraft struct {
	Location                                                           string
	Opening, Acquisitions, Depreciation, Impairment, Disposed, Closing int64
	Charges                                                            []AssetChange
	Difference                                                         *int64
}

// ReviewAsset reconstructs the opening and previews month-end charges.
// Mid-month impairments/disposals stop for separate policy review. A
// month-end impairment starts a prospective schedule the following month.
func ReviewAsset(w ReviewWindow, a Asset, events []AssetChange, gl *int64) (AssetDraft, error) {
	if !w.valid() || a.Property != w.Property || !authorized(a.Maker, a.Checker) || !token(a.ID) || !token(a.Category) || !token(a.Location) || !token(a.Source) || !validDate(a.Acquired) || a.Acquired > w.AsOf || !validDate(a.FirstPeriod) || a.FirstPeriod < a.Acquired || a.FirstPeriod[8:] != "01" || a.Months < 1 || a.Months > 1200 || a.Cost <= 0 || a.Residual < 0 || a.Residual > a.Cost || len(events) > 10000 {
		return AssetDraft{}, ErrInput
	}
	r := AssetDraft{Location: a.Location, Closing: a.Cost}
	if a.Acquired <= w.ClosedThrough {
		r.Opening = a.Cost
	} else {
		r.Acquisitions = a.Cost
	}
	start, _ := time.Parse(time.DateOnly, a.FirstPeriod)
	carrying, life, step := a.Cost, a.Months, int64(1)
	disposed := false
	charge := func(until string) error {
		for step <= life && !disposed {
			end := start.AddDate(0, int(step), -1)
			if end.Year() > 9999 || end.Format(time.DateOnly) > until {
				break
			}
			k, err := PeriodCharge(carrying, a.Residual, life, step)
			if err != nil {
				return err
			}
			date := end.Format(time.DateOnly)
			r.Closing -= k
			if date <= w.ClosedThrough {
				r.Opening -= k
			} else {
				r.Depreciation += k
				r.Charges = append(r.Charges, AssetChange{Property: w.Property, AssetID: a.ID, ID: a.ID + "/" + date, Date: date, Kind: "charge", Location: r.Location, Kobo: k})
			}
			step++
		}
		return nil
	}
	last := a.Acquired
	seen := map[string]AssetChange{}
	for _, e := range events {
		if e.Property != w.Property || e.AssetID != a.ID || !token(e.ID) || !validDate(e.Date) || !authorized(e.Maker, e.Checker) || !token(e.Reason) {
			return AssetDraft{}, ErrInput
		}
		if e.Date > w.AsOf {
			continue
		}
		if old, ok := seen[e.ID]; ok {
			if old != e {
				return AssetDraft{}, ErrConflict
			}
			continue
		}
		if disposed || e.Date < last || e.Date <= w.ClosedThrough {
			return AssetDraft{}, ErrReview
		}
		seen[e.ID] = e
		last = e.Date
		if err := charge(e.Date); err != nil {
			return AssetDraft{}, err
		}
		d, _ := time.Parse(time.DateOnly, e.Date)
		next := d.AddDate(0, 0, 1)
		if e.Kind != "transfer" && (next.Day() != 1 || e.Date < a.FirstPeriod) {
			return AssetDraft{}, ErrReview
		}
		switch e.Kind {
		case "transfer":
			if !token(e.Location) || e.Kobo != 0 || e.Location == r.Location {
				return AssetDraft{}, ErrReview
			}
			r.Location = e.Location
		case "impair":
			if e.Kobo <= 0 || e.Kobo > r.Closing-a.Residual || step > life {
				return AssetDraft{}, ErrReview
			}
			r.Impairment += e.Kobo
			r.Closing -= e.Kobo
			carrying, life, step, start = r.Closing, life-step+1, 1, next
		case "dispose":
			if e.Kobo != 0 {
				return AssetDraft{}, ErrReview
			}
			r.Disposed, r.Closing, disposed = r.Closing, 0, true
		default:
			return AssetDraft{}, ErrInput
		}
	}
	if err := charge(w.AsOf); err != nil {
		return AssetDraft{}, err
	}
	var err error
	r.Difference, err = difference(r.Closing, gl)
	if err != nil {
		return AssetDraft{}, err
	}
	return r, nil
}

// Payroll evidence is aggregate per department. No employee, rate or bank data.
type PayrollBatch struct {
	Property, ID, Date, Maker, Checker string
	Control                            PayrollControl
	Departments                        map[string]PayrollControl
}
type PayrollLine struct {
	Department, Dimension string
	Kobo                  int64
}

func DraftPayroll(w ReviewWindow, p PayrollBatch, reverse bool) ([]PayrollLine, error) {
	if !w.valid() || w.Property != p.Property || !authorized(p.Maker, p.Checker) || !token(p.ID) || !validDate(p.Date) || p.Date <= w.ClosedThrough || p.Date > w.AsOf || len(p.Departments) == 0 || len(p.Departments) > 500 || p.Control.Check() != nil {
		return nil, ErrReview
	}
	var sum PayrollControl
	var lines []PayrollLine
	for id, d := range p.Departments {
		if !token(id) || d.Check() != nil {
			return nil, ErrInput
		}
		for _, x := range []struct {
			dst    *int64
			v      int64
			key    string
			credit bool
		}{
			{&sum.Gross, d.Gross, "gross", false}, {&sum.EmployerCost, d.EmployerCost, "employer expense", false}, {&sum.Net, d.Net, "payable", true}, {&sum.Withheld, d.Withheld, "withheld", true}, {&sum.Advances, d.Advances, "advance recovery", true}, {&sum.Liability, d.Liability, "", true},
		} {
			if err := accumulate(x.dst, x.v); err != nil {
				return nil, err
			}
			if x.key == "" || x.v == 0 {
				continue
			}
			if x.credit != reverse {
				x.v = -x.v
			}
			lines = append(lines, PayrollLine{id, x.key, x.v})
		}
		if d.EmployerCost != 0 {
			v := -d.EmployerCost
			if reverse {
				v = -v
			}
			lines = append(lines, PayrollLine{id, "employer payable", v})
		}
	}
	if sum != p.Control {
		return nil, ErrReview
	}
	if _, err := add(sum.Gross, sum.EmployerCost); err != nil {
		return nil, err
	}
	sort.Slice(lines, func(i, j int) bool {
		a, b := lines[i], lines[j]
		return a.Department < b.Department || a.Department == b.Department && a.Dimension < b.Dimension
	})
	return lines, nil
}

type BudgetVersion struct {
	Property, Department, Account, Month, Maker, Checker, Note string
	Version                                                    int
	Kobo                                                       int64
	Expense                                                    bool
}
type PlanReview struct {
	Approved            BudgetVersion
	Actual, Delta       int64
	Fraction            *big.Rat
	Favourable, Pending bool
}

// Draft edits never replace an approved comparator. A submitted revision
// carries its own maker and checker. Forecast assumptions are separate.
func ReviewBudget(w ReviewWindow, versions []BudgetVersion, actual int64) (PlanReview, error) {
	if !w.valid() || len(versions) == 0 || len(versions) > 1000 {
		return PlanReview{}, ErrInput
	}
	first := versions[0]
	if first.Property != w.Property || !token(first.Department) || !token(first.Account) || !validDate(first.Month+"-01") || first.Month != w.AsOf[:7] {
		return PlanReview{}, ErrInput
	}
	r := PlanReview{Actual: actual}
	for i, v := range versions {
		if v.Property != first.Property || v.Month != first.Month || v.Account != first.Account || v.Department != first.Department || v.Expense != first.Expense || v.Version != i+1 || v.Kobo < 0 || !token(v.Maker) || len(v.Note) > 300 {
			return PlanReview{}, ErrConflict
		}
		if v.Checker == "" {
			r.Pending = true
			continue
		}
		if !authorized(v.Maker, v.Checker) {
			return PlanReview{}, ErrReview
		}
		r.Approved = v
		r.Pending = false
	}
	if r.Approved.Version == 0 {
		return PlanReview{}, ErrReview
	}
	var err error
	r.Delta, r.Fraction, r.Favourable, err = Variance(actual, r.Approved.Kobo, first.Expense)
	if err != nil {
		return PlanReview{}, err
	}
	return r, nil
}

// CostRatios takes approved period totals and an independently measured
// average inventory balance. Unknown and zero denominators stay undefined.
func CostRatios(foodCost, foodRevenue, costOfSales, averageStock *int64) (food, turns *big.Rat) {
	ratio := func(n, d *int64) *big.Rat {
		if n == nil || d == nil || *d <= 0 || *n < 0 {
			return nil
		}
		return big.NewRat(*n, *d)
	}
	return ratio(foodCost, foodRevenue), ratio(costOfSales, averageStock)
}
