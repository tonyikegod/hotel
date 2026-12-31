package financeops

import "context"

// StockEvidence binds a movement to an item and policy. Base units are
// integers after exact BaseUnits conversion. Never infer from a REAL balance.
type StockEvidence struct {
	Movement
	Property, Item, Unit, Policy, Reason, Checker, Original string
}
type StockPeriod struct {
	ReviewWindow
	Item, Unit                 string
	Opening                    map[string]Balance
	ExpensedPurchases, Control *int64
}
type CostReview struct {
	Opening, Received, Consumed, Waste, CountLoss, CountGain, Closing Balance
	Stores                                                            map[string]Balance
	Difference, ExpenseDifference                                     *int64
	Events                                                            []Result
}

func totalBalance(dst *Balance, v Balance) error {
	b, err := increase(*dst, v.Units, v.Kobo)
	if err == nil {
		*dst = b
	}
	return err
}

// ReviewCost is an all-or-nothing dry run over one bounded period. Only
// approved, immutable input sets may become the basis of a later opening.
// The caller must enforce uniqueness across snapshots before integration.
func ReviewCost(ctx context.Context, p StockPeriod, events []StockEvidence) (CostReview, error) {
	if !p.valid() || !token(p.Item) || !token(p.Unit) || len(events) > 10000 || len(p.Opening) > 256 {
		return CostReview{}, ErrInput
	}
	s, err := Open(p.ClosedThrough, p.Opening)
	if err != nil {
		return CostReview{}, err
	}
	out := CostReview{Events: make([]Result, 0, len(events))}
	s.seen = make(map[string]Result, len(events))
	for store, b := range p.Opening {
		if !token(store) || b.Units > 0 && b.Kobo == 0 {
			return CostReview{}, ErrReview
		}
		if totalBalance(&out.Opening, b) != nil {
			return CostReview{}, ErrRange
		}
	}
	seen := make(map[string]int, len(events))
	returned := map[string]Balance{}
	for i, e := range events {
		if err := ctx.Err(); err != nil {
			return CostReview{}, err
		}
		m := e.Movement
		if e.Property != p.Property || e.Item != p.Item || e.Unit != p.Unit || e.Policy != p.Policy || !token(m.Source) || !token(m.Actor) || !token(m.Department) || m.Date <= p.ClosedThrough || m.Date > p.AsOf {
			return CostReview{}, ErrInput
		}
		if j, ok := seen[m.Source]; ok {
			if events[j] != e {
				return CostReview{}, ErrConflict
			}
			continue
		}
		seen[m.Source] = i
		if (m.Kind == "return") != (e.Original != "") {
			return CostReview{}, ErrInput
		}
		var dest *Balance
		switch m.Kind {
		case "receipt", "gain":
			if m.ReceiptKobo <= 0 {
				return CostReview{}, ErrReview
			}
			dest = &out.Received
			if m.Kind == "gain" {
				dest = &out.CountGain
				m.Kind = "receipt"
			}
		case "loss", "waste":
			dest = &out.Waste
			if m.Kind == "loss" {
				dest = &out.CountLoss
				m.Kind = "waste"
			}
		case "sale", "staff", "complimentary":
			dest = &out.Consumed
		case "transfer":
		case "return":
			orig, ok := s.seen[e.Original]
			if !ok || (orig.Kind != "sale" && orig.Kind != "staff" && orig.Kind != "complimentary") || orig.Store != m.Store || orig.Department != m.Department || m.ReceiptKobo != 0 || m.Units <= 0 {
				return CostReview{}, ErrReview
			}
			// Round cumulative returned shares of the original issue, never today's
			// moving average. The last return restores every remaining kobo.
			prev := returned[e.Original]
			if m.Units > orig.Units-prev.Units {
				return CostReview{}, ErrReview
			}
			units := prev.Units + m.Units
			k, err := ratio(orig.CarriedKobo, units, orig.Units, false)
			if err != nil {
				return CostReview{}, err
			}
			m.Kind, m.ReceiptKobo = "receipt", k-prev.Kobo
			returned[e.Original] = Balance{units, k}
			out.Consumed.Units -= m.Units
			out.Consumed.Kobo -= m.ReceiptKobo
		default:
			return CostReview{}, ErrInput
		}
		switch e.Kind {
		case "return", "loss", "gain", "waste":
			if !authorized(m.Actor, e.Checker) || !token(e.Reason) {
				return CostReview{}, ErrReview
			}
		}
		r, err := s.Apply(m)
		if err != nil {
			return CostReview{}, err
		}
		r.Movement = e.Movement
		out.Events = append(out.Events, r)
		if dest != nil && totalBalance(dest, Balance{m.Units, r.CarriedKobo}) != nil {
			return CostReview{}, ErrRange
		}
	}
	out.Stores = s.stores
	for _, v := range s.stores {
		if totalBalance(&out.Closing, v) != nil {
			return CostReview{}, ErrRange
		}
	}
	in, used := out.Opening, out.Consumed
	if totalBalance(&in, out.Received) != nil || totalBalance(&in, out.CountGain) != nil || totalBalance(&used, out.Waste) != nil || totalBalance(&used, out.CountLoss) != nil {
		return CostReview{}, ErrRange
	}
	if p.ExpensedPurchases != nil {
		if *p.ExpensedPurchases < 0 {
			return CostReview{}, ErrInput
		}
		d := used.Kobo - *p.ExpensedPurchases
		out.ExpenseDifference = &d
	}
	if totalBalance(&used, out.Closing) != nil || in != used {
		return CostReview{}, ErrReview
	}
	out.Difference, err = difference(out.Closing.Kobo, p.Control)
	if err != nil {
		return CostReview{}, err
	}
	if err := ctx.Err(); err != nil {
		return CostReview{}, err
	}
	return out, nil
}
