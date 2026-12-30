package financeops

import (
	"strings"
	"time"
)

// A line is priced per integer base unit. Tax, discounts and non-PO
// exceptions need a separately reviewed policy before entering this path.
type Scope struct {
	Property, Supplier, PO, Line, Item, Unit string
}

type Order struct {
	Scope
	Maker, Checker   string
	Units, PriceKobo int64
}

type Delivery struct {
	Scope
	GRN, Date          string
	Accepted, Rejected int64
}

type Bill struct {
	Scope
	Source, Reference, GRN, Date, Due string
	Units, PriceKobo, TotalKobo       int64
}

type Allocation struct {
	Scope
	Source, Invoice, Kind, Date string
	Kobo                        int64
}

type Payable struct {
	Bill
	Paid, Credited, Outstanding int64
	DaysOverdue                 int
}

type Match struct {
	Backorder, Unbilled, Outstanding int64
	Payables                         []Payable
}

// ReviewOrder evaluates one approved line as of a local business date.
// All inputs belong to that line. Duplicate references across different
// orders require a property + supplier unique constraint at integration.
func ReviewOrder(o Order, asOf string, deliveries []Delivery, bills []Bill, allocations []Allocation) (Match, error) {
	if o.Property == "" || o.Supplier == "" || o.PO == "" || o.Line == "" || o.Item == "" || o.Unit == "" || !validDate(asOf) || o.PriceKobo <= 0 || o.Units <= 0 {
		return Match{}, ErrInput
	}
	if o.Maker == "" || o.Checker == "" || o.Maker == o.Checker {
		return Match{}, ErrReview
	}
	out := Match{Backorder: o.Units}
	received := make(map[string]Delivery)
	for _, d := range deliveries {
		if d.Scope != o.Scope || !validDate(d.Date) || d.GRN == "" || d.Accepted < 0 || d.Rejected < 0 {
			return Match{}, ErrInput
		}
		if d.Date > asOf {
			continue
		}
		if prev, ok := received[d.GRN]; ok {
			if prev != d {
				return Match{}, ErrConflict
			}
			continue
		}
		if d.Accepted > out.Backorder {
			return Match{}, ErrReview
		}
		received[d.GRN] = d
		out.Backorder -= d.Accepted
		out.Unbilled += d.Accepted
	}
	index := make(map[string]int)
	references := make(map[string]bool)
	now, _ := time.Parse(time.DateOnly, asOf)
	for _, b := range bills {
		if b.Scope != o.Scope || !validDate(b.Date) || !validDate(b.Due) || b.Due < b.Date || b.Source == "" {
			return Match{}, ErrInput
		}
		if b.Date > asOf {
			continue
		}
		if i, ok := index[b.Source]; ok {
			if out.Payables[i].Bill != b {
				return Match{}, ErrConflict
			}
			continue
		}
		ref := strings.ToUpper(strings.Join(strings.Fields(b.Reference), " "))
		d, ok := received[b.GRN]
		if ref == "" || references[ref] || !ok || b.Date < d.Date || b.Units <= 0 || b.Units > d.Accepted || b.PriceKobo != o.PriceKobo {
			return Match{}, ErrReview
		}
		total, err := ratio(b.Units, o.PriceKobo, 1, true)
		if err != nil {
			return Match{}, err
		}
		if total != b.TotalKobo {
			return Match{}, ErrReview
		}
		d.Accepted -= b.Units
		received[b.GRN] = d
		out.Unbilled -= b.Units
		index[b.Source], references[ref] = len(out.Payables), true
		out.Payables = append(out.Payables, Payable{Bill: b, Outstanding: total})
	}
	seen := make(map[string]Allocation)
	for _, a := range allocations {
		if a.Scope != o.Scope || a.Source == "" || !validDate(a.Date) || a.Kobo <= 0 {
			return Match{}, ErrInput
		}
		if a.Date > asOf {
			continue
		}
		if prev, ok := seen[a.Source]; ok {
			if prev != a {
				return Match{}, ErrConflict
			}
			continue
		}
		i, ok := index[a.Invoice]
		if !ok {
			return Match{}, ErrReview
		}
		p := &out.Payables[i]
		if a.Date < p.Date || a.Kobo > p.Outstanding {
			return Match{}, ErrReview
		}
		switch a.Kind {
		case "payment":
			p.Paid += a.Kobo
		case "credit":
			p.Credited += a.Kobo
		default:
			return Match{}, ErrReview
		}
		p.Outstanding -= a.Kobo
		seen[a.Source] = a
	}
	for i := range out.Payables {
		p := &out.Payables[i]
		if p.Outstanding > 0 && p.Due < asOf {
			due, _ := time.Parse(time.DateOnly, p.Due)
			p.DaysOverdue = int((now.Unix() - due.Unix()) / 86400)
		}
		var err error
		out.Outstanding, err = add(out.Outstanding, p.Outstanding)
		if err != nil {
			return Match{}, err
		}
	}
	return out, nil
}
