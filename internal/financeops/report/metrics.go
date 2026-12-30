// Package report calculates non-posting previews from already authorized,
// preclassified hotel totals. It has no database, policy defaults or writers.
package report

import (
	"errors"
	"math/big"
	"time"
)

var (
	ErrScope   = errors.New("period, property or policy mismatch")
	ErrSource  = errors.New("incomplete or conflicting source")
	ErrAmount  = errors.New("invalid quantity or out-of-range amount")
	ErrVersion = errors.New("unexpected review version")
)

// Period joins the exact hotel-local [From, To) interval used on both sides.
// Policy identifies the reviewed treatment of tax, comps, refunds, room
// moves, out-of-service rooms and the operating revenue and cost perimeter.
type Period struct {
	Property, From, To, Zone, Policy string
}

func (p Period) valid() bool {
	_, start := time.Parse(time.DateOnly, p.From)
	_, end := time.Parse(time.DateOnly, p.To)
	return start == nil && end == nil && p.From < p.To && p.Property != "" && p.Policy != "" && p.Zone != "" && p.Zone != "Local"
}

// Nil amounts indicate missing evidence. An explicit zero is a known value.
type Financial struct {
	Period
	Revision, State                    string
	RoomKobo, RevenueKobo, ExpenseKobo *int64
}

type Nights struct {
	Period
	Revision        string
	Sold, Available *int64
}

type Indicators struct {
	Period
	FinancialRevision, NightsRevision, State string
	ADR, Occupancy, RevPAR, TRevPAR, GOPPAR  *big.Rat
	GOPKobo                                  *int64
}

// Fractions retain all precision until presentation. Occupancy is a ratio,
// all other ratios are kobo per night. Undefined ratios stay nil.
func per(amount, denominator *int64) *big.Rat {
	if amount == nil || denominator == nil || *denominator == 0 {
		return nil
	}
	return big.NewRat(*amount, *denominator)
}

func Measure(f Financial, n Nights) (Indicators, error) {
	if !f.Period.valid() || f.Period != n.Period {
		return Indicators{}, ErrScope
	}
	if f.Revision == "" || n.Revision == "" || (f.State != "open" && f.State != "running" && f.State != "closed") {
		return Indicators{}, ErrSource
	}
	if n.Sold != nil && *n.Sold < 0 || n.Available != nil && *n.Available < 0 {
		return Indicators{}, ErrAmount
	}
	if n.Sold != nil && n.Available != nil && *n.Sold > *n.Available {
		return Indicators{}, ErrAmount
	}
	r := Indicators{Period: f.Period, FinancialRevision: f.Revision, NightsRevision: n.Revision, State: f.State}
	r.ADR = per(f.RoomKobo, n.Sold)
	r.Occupancy = per(n.Sold, n.Available)
	r.RevPAR = per(f.RoomKobo, n.Available)
	r.TRevPAR = per(f.RevenueKobo, n.Available)
	if f.RevenueKobo != nil && f.ExpenseKobo != nil {
		diff := new(big.Int).Sub(big.NewInt(*f.RevenueKobo), big.NewInt(*f.ExpenseKobo))
		if !diff.IsInt64() {
			return Indicators{}, ErrAmount
		}
		gop := diff.Int64()
		r.GOPKobo = &gop
		r.GOPPAR = per(r.GOPKobo, n.Available)
	}
	return r, nil
}
