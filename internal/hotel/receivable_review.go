package hotel

import (
	"context"
	"math"
	"time"
)

// OpenItem is the reviewed, unpaid part of one document at a particular
// cutoff. It must come from a trusted property-scoped source. Invoices are
// immutable copies of bills and are never summed to infer these balances.
type OpenItem struct {
	Property, Ref, Document, AsOf, Due string
	Kobo                               int64
	Disputed                           bool
}

// ReceivableReview is a read-only breakdown of guest control. A disputed
// amount is shown separately. It is not added again to an ageing bucket.
type ReceivableReview struct {
	AsOf string

	Current, Days1To30, Days31To60, Days61To90, Older int64
	Disputed, UnknownDue, Advances, Unassigned        int64
	Control                                           int64
}

// ReviewReceivables reads the same hotel-local end of day as Statements.
// The caller binds property and Hotel from the same authorized session.
// Unclassified amounts remain visible, including unlinked opening balances.
func (h *Hotel) ReviewReceivables(ctx context.Context, property, asOf string, items []OpenItem) (ReceivableReview, error) {
	var empty ReceivableReview
	end, err := time.Parse(dateLayout, asOf)
	if err != nil || asOf > h.Today() || asOf < "2000-01-01" || !accountingTokenV1.MatchString(property) || len(items) > 100000 {
		return empty, invalid("check the property, reporting day and open item count")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	mark := addDays(asOf, 1)
	p, err := h.positions(tx, []string{mark}, "", mark, nil)
	if err != nil {
		return empty, err
	}
	return reviewGuestControl(ctx, property, end, p.at[mark], items)
}

func reviewGuestControl(ctx context.Context, property string, end time.Time, p position, items []OpenItem) (ReceivableReview, error) {
	var empty ReceivableReview
	r := ReceivableReview{AsOf: end.Format(dateLayout), Control: p.nets["guests"]}
	var positive int64
	for _, k := range p.guests {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		switch {
		case k > 0:
			if k > math.MaxInt64-positive {
				return empty, invalid("guest balances exceed the kobo limit")
			}
			positive += k
		case k < 0:
			if k < r.Advances-math.MaxInt64 {
				return empty, invalid("guest advances exceed the kobo limit")
			}
			r.Advances -= k
		}
	}
	net := positive - r.Advances
	if net > 0 && r.Control < math.MinInt64+net || net < 0 && r.Control > math.MaxInt64+net {
		return empty, invalid("unassigned guest balance exceeds the kobo limit")
	}
	r.Unassigned = r.Control - net
	r.UnknownDue = positive
	seen := make(map[string]bool, len(items))
	applied := make(map[string]int64)
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if item.Property != property || item.AsOf != r.AsOf || item.Document == "" || item.Ref == "" || seen[item.Document] {
			return empty, invalid("check the property, day and unique document reference")
		}
		balance := p.guests[item.Ref]
		if balance <= 0 || item.Kobo <= 0 || item.Kobo > balance-applied[item.Ref] {
			return empty, invalid("the open item does not fit the guest balance")
		}
		due, err := time.Parse(dateLayout, item.Due)
		if err != nil {
			return empty, invalid("an open item needs a reviewed due date")
		}
		seen[item.Document] = true
		applied[item.Ref] += item.Kobo
		r.UnknownDue -= item.Kobo
		days := (end.Unix() - due.Unix()) / 86400
		switch {
		case item.Disputed:
			r.Disputed += item.Kobo
		case days <= 0:
			r.Current += item.Kobo
		case days <= 30:
			r.Days1To30 += item.Kobo
		case days <= 60:
			r.Days31To60 += item.Kobo
		case days <= 90:
			r.Days61To90 += item.Kobo
		default:
			r.Older += item.Kobo
		}
	}
	return r, nil
}
