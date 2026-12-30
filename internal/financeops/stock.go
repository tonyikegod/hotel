// Package financeops evaluates isolated, non-posting accounting scenarios.
// Callers must supply approved, property-scoped inputs in effective order.
package financeops

import (
	"errors"
	"math"
	"math/bits"
	"time"
)

var (
	ErrInput    = errors.New("missing or invalid source data")
	ErrRange    = errors.New("amount or quantity outside supported range")
	ErrConflict = errors.New("source already has different details")
	ErrReview   = errors.New("requires review")
)

func validDate(day string) bool {
	_, err := time.Parse(time.DateOnly, day)
	return err == nil
}

func add(a, b int64) (int64, error) {
	if a < 0 || b < 0 || b > math.MaxInt64-a {
		return 0, ErrRange
	}
	return a + b, nil
}

// ratio computes a*b/d without intermediate truncation or signed overflow.
// Exact conversion rejects fractions. Shadow costs round half up in kobo.
func ratio(a, b, d int64, exact bool) (int64, error) {
	if a < 0 || b < 0 || d <= 0 {
		return 0, ErrInput
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi >= uint64(d) {
		return 0, ErrRange
	}
	q, r := bits.Div64(hi, lo, uint64(d))
	if exact && r != 0 {
		return 0, ErrReview
	}
	if q > math.MaxInt64 {
		return 0, ErrRange
	}
	if r*2 >= uint64(d) {
		return add(int64(q), 1)
	}
	return int64(q), nil
}

func BaseUnits(quantity, numerator, denominator int64) (int64, error) {
	if numerator <= 0 {
		return 0, ErrInput
	}
	return ratio(quantity, numerator, denominator, true)
}

type Balance struct {
	Units, Kobo int64
}

type Movement struct {
	Source, Date, Actor, Department string
	Kind, Store, Destination        string
	Units, ReceiptKobo              int64
}

type Result struct {
	Movement
	Before, After, ToBefore, ToAfter Balance
	CarriedKobo                      int64
}

// Shadow is a single item, base unit and policy in one property. Its lifetime
// is one bounded fixture replay. It is never shared between writers.
type Shadow struct {
	last   string
	stores map[string]Balance
	seen   map[string]Result
}

func Open(cutoff string, opening map[string]Balance) (*Shadow, error) {
	if !validDate(cutoff) || len(opening) == 0 {
		return nil, ErrInput
	}
	s := &Shadow{cutoff, make(map[string]Balance), make(map[string]Result)}
	for k, v := range opening {
		if k == "" || v.Units < 0 || v.Kobo < 0 || v.Units == 0 && v.Kobo != 0 {
			return nil, ErrInput
		}
		s.stores[k] = v
	}
	return s, nil
}

func increase(b Balance, units, cost int64) (Balance, error) {
	q, err := add(b.Units, units)
	if err != nil {
		return Balance{}, err
	}
	k, err := add(b.Kobo, cost)
	return Balance{q, k}, err
}

func (s *Shadow) Apply(m Movement) (Result, error) {
	if prior, ok := s.seen[m.Source]; ok {
		if prior.Movement != m {
			return Result{}, ErrConflict
		}
		return prior, nil
	}
	b, ok := s.stores[m.Store]
	if !ok || m.Source == "" || m.Actor == "" || m.Department == "" || !validDate(m.Date) || m.Units <= 0 {
		return Result{}, ErrInput
	}
	if m.Date < s.last || (m.Kind == "transfer") != (m.Destination != "") {
		return Result{}, ErrReview
	}
	r := Result{Movement: m, Before: b}
	var err error
	switch m.Kind {
	case "receipt":
		r.CarriedKobo = m.ReceiptKobo
		r.After, err = increase(b, m.Units, m.ReceiptKobo)
	case "sale", "waste", "staff", "complimentary", "transfer":
		if m.Units > b.Units || m.ReceiptKobo != 0 {
			return Result{}, ErrReview
		}
		// Leave all rounding residuals in the source until final depletion.
		r.CarriedKobo, err = ratio(b.Kobo, m.Units, b.Units, false)
		if err != nil {
			return Result{}, err
		}
		r.After = Balance{b.Units - m.Units, b.Kobo - r.CarriedKobo}
		if m.Kind == "transfer" {
			r.ToBefore, ok = s.stores[m.Destination]
			if !ok || m.Destination == m.Store {
				return Result{}, ErrInput
			}
			r.ToAfter, err = increase(r.ToBefore, m.Units, r.CarriedKobo)
		}
	default:
		return Result{}, ErrReview
	}
	if err != nil {
		return Result{}, err
	}
	if m.Kind == "transfer" {
		s.stores[m.Destination] = r.ToAfter
	}
	s.last, s.stores[m.Store], s.seen[m.Source] = m.Date, r.After, r
	return r, nil
}
