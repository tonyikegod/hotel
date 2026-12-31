package financeops

import (
	"hms/internal/hotel"
	"math"
	"math/big"
	"strconv"
)

// LegacyUnits uses the shortest round-trip decimal of a stored quantity.
// It cannot recover digits already lost to the legacy round3 operation.
func LegacyUnits(q float64, scale int64) (int64, error) {
	if scale <= 0 || math.IsNaN(q) || math.IsInf(q, 0) || math.Abs(q) >= 1<<53 {
		return 0, ErrInput
	}
	v, ok := new(big.Rat).SetString(strconv.FormatFloat(q, 'f', -1, 64))
	if !ok {
		return 0, ErrInput
	}
	v.Mul(v, big.NewRat(scale, 1))
	if !v.IsInt() || !v.Num().IsInt64() {
		return 0, ErrReview
	}
	return v.Num().Int64(), nil
}

type QuantityCheck struct {
	ID, Delta, After int64
	Kind             string
	NeedsCost        bool
}

// AuditQuantities checks a single item's ascending page against its preceding
// checkpoint. A receipt always needs separate evidence of its historical cost.
// Staff names, free text and reference fields never enter the result.
func AuditQuantities(priorID, opening, scale int64, rows []hotel.StockMove) ([]QuantityCheck, error) {
	if priorID < 0 || opening < 0 || scale <= 0 || len(rows) > 10000 {
		return nil, ErrInput
	}
	out := make([]QuantityCheck, 0, len(rows))
	for _, m := range rows {
		d, err := LegacyUnits(m.Qty, scale)
		if err != nil {
			return nil, err
		}
		after, err := LegacyUnits(m.OnHandAfter, scale)
		if err != nil {
			return nil, err
		}
		if m.ID <= priorID || after < 0 || after-opening != d {
			return nil, ErrReview
		}
		switch m.Kind {
		case "receive", "sale_void":
			if d <= 0 {
				return nil, ErrReview
			}
		case "sale", "issue":
			if d >= 0 {
				return nil, ErrReview
			}
		case "count":
		default:
			return nil, ErrReview
		}
		out = append(out, QuantityCheck{m.ID, d, after, m.Kind, d > 0})
		opening, priorID = after, m.ID
	}
	return out, nil
}
