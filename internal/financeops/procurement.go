package financeops

import (
	"context"
	"strings"
	"time"
)

// ReviewWindow is a single authorized NGN snapshot, in Lagos civil dates.
// The caller supplies verified identities, rights and source evidence.
// No identity in an input file grants authority to write or approve.
type ReviewWindow struct{ Property, Currency, ClosedThrough, AsOf, Policy string }

func (w ReviewWindow) valid() bool {
	return token(w.Property) && w.Currency == "NGN" && validDate(w.ClosedThrough) && validDate(w.AsOf) && w.ClosedThrough < w.AsOf && token(w.Policy)
}
func token(s string) bool {
	return s != "" && len(s) <= 96 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\n\r\t\x00")
}
func normalized(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), " ")) }

// PurchaseEvent is evidence, not a command. One request = one PO line.
// Parent identifies the supplier, request, receipt, invoice or application.
// Kobo means price per base unit on requests and invoices, amount otherwise.
// All supplements are explicit document amounts. No tax rate is inferred.
type PurchaseEvent struct {
	Property, ID, Kind, Parent, Date, Maker, Checker               string
	Reference, Item, Unit, Due, Reason                             string
	Service                                                        bool
	Units, Rejected, Kobo, Discount, Freight, Tax, Total, TermDays int64
}
type OrderReview struct {
	ID, Supplier                 string
	Service, Approved, Cancelled bool
	Backorder, Unbilled          int64
}
type BillReview struct {
	ID, Supplier, Receipt, Due string
	Total, Open, Tax           int64
	Accepted, Disputed         bool
	DaysOverdue                int
}
type Exception struct{ Source, Reason string }
type Procurement struct {
	Orders                               []OrderReview
	Bills                                []BillReview
	Issues                               []Exception
	Outstanding, Disputed, Deposits, Tax int64
	Aging                                [5]int64 // current, 1–30, 31–60, 61–90, over 90
	Difference                           *int64
}

func accumulate(dst *int64, n int64) error {
	v, err := add(*dst, n)
	if err == nil {
		*dst = v
	}
	return err
}
func difference(total int64, control *int64) (*int64, error) {
	if control == nil {
		return nil, nil
	}
	d, _, _, err := Variance(total, *control, false)
	if err != nil {
		return nil, err
	}
	return &d, nil
}
func authorized(maker, checker string) bool {
	return token(maker) && token(checker) && !strings.EqualFold(maker, checker)
}
func invoiceAmount(e PurchaseEvent) (int64, error) {
	base, err := ratio(e.Units, e.Kobo, 1, true)
	if err != nil {
		return 0, err
	}
	if e.Discount > base || e.Discount < 0 {
		return 0, ErrReview
	}
	net, err := add(base-e.Discount, e.Freight)
	if err != nil {
		return 0, err
	}
	return add(net, e.Tax)
}

// ReviewPurchases evaluates an ordered, bounded evidence set. Exact retries
// collapse. Missing parents, changed retries and illegal transitions invalidate
// the whole snapshot. An invoice exception consumes no receipt or credit.
func ReviewPurchases(ctx context.Context, w ReviewWindow, events []PurchaseEvent, control *int64) (Procurement, error) {
	if !w.valid() || len(events) > 50000 {
		return Procurement{}, ErrInput
	}
	var out Procurement
	seen := map[string]PurchaseEvent{}
	vendors := map[string]bool{}
	names := map[string]bool{}
	orders := map[string]int{}
	approvers := map[string]string{}
	receipts := map[string]int64{}
	bills := map[string]int{}
	refs := map[[2]string]bool{}
	payments := map[string]bool{}
	reversed := map[string]bool{}
	last := w.ClosedThrough
	for _, e := range events {
		if err := ctx.Err(); err != nil {
			return Procurement{}, err
		}
		if !e.validShape() || e.Property != w.Property || !validDate(e.Date) || !token(e.ID) || !authorized(e.Maker, e.Checker) || len(e.Reference) > 128 || len(e.Reason) > 256 {
			return Procurement{}, ErrInput
		}
		if e.Date > w.AsOf {
			continue
		}
		if prior, ok := seen[e.ID]; ok {
			if prior != e {
				return Procurement{}, ErrConflict
			}
			continue
		}
		if e.Date <= w.ClosedThrough || e.Date < last {
			return Procurement{}, ErrReview
		}
		last = e.Date
		parent, exists := seen[e.Parent]
		if e.Kind != "supplier" && !exists {
			return Procurement{}, ErrReview
		}
		ref := normalized(e.Reference)
		switch e.Kind {
		case "supplier":
			if e.Parent != "" || ref == "" || names[ref] || e.TermDays < 0 || e.TermDays > 3650 {
				return Procurement{}, ErrConflict
			}
			vendors[e.ID], names[ref] = true, true
		case "suspend", "resume":
			if parent.Kind != "supplier" || vendors[e.Parent] != (e.Kind == "suspend") || !token(e.Reason) {
				return Procurement{}, ErrReview
			}
			vendors[e.Parent] = e.Kind == "resume"
		case "request":
			if !vendors[e.Parent] || !token(e.Item) || !token(e.Unit) || e.Units <= 0 || e.Kobo <= 0 {
				return Procurement{}, ErrReview
			}
			orders[e.ID] = len(out.Orders)
			out.Orders = append(out.Orders, OrderReview{ID: e.ID, Supplier: e.Parent, Service: e.Service, Backorder: e.Units})
		case "approve", "cancel", "receipt", "service":
			i, ok := orders[e.Parent]
			if !ok {
				return Procurement{}, ErrReview
			}
			o := &out.Orders[i]
			if o.Cancelled || !authorized(parent.Maker, e.Checker) {
				return Procurement{}, ErrReview
			}
			switch e.Kind {
			case "approve":
				if o.Approved || !vendors[o.Supplier] {
					return Procurement{}, ErrReview
				}
				approvers[o.ID] = e.Checker
				o.Approved = true
			case "cancel":
				if o.Backorder != parent.Units || !token(e.Reason) {
					return Procurement{}, ErrReview
				}
				o.Cancelled = true
				o.Backorder = 0
			default:
				if !o.Approved || !vendors[o.Supplier] || o.Service != (e.Kind == "service") || e.Units < 0 || e.Rejected < 0 || e.Units == 0 && e.Rejected == 0 || e.Units > o.Backorder {
					return Procurement{}, ErrReview
				}
				receipts[e.ID] = e.Units
				o.Backorder -= e.Units
				o.Unbilled += e.Units
			}
		case "return", "invoice":
			remaining, ok := receipts[e.Parent]
			if !ok {
				return Procurement{}, ErrReview
			}
			o := &out.Orders[orders[parent.Parent]]
			if e.Kind == "return" {
				if o.Service || e.Units <= 0 || e.Units > remaining || !token(e.Reason) {
					return Procurement{}, ErrReview
				}
				o.Backorder += e.Units
			} else {
				key := [2]string{o.Supplier, ref}
				if ref == "" || !validDate(e.Due) || e.Due < e.Date {
					return Procurement{}, ErrInput
				}
				if refs[key] {
					out.Issues = append(out.Issues, Exception{e.ID, "duplicate invoice"})
					break
				}
				refs[key] = true
				amount, err := invoiceAmount(e)
				if err != nil {
					return Procurement{}, err
				}
				if !matchesReceipt(seen[o.ID], approvers[o.ID], parent, remaining, e) || amount != e.Total || amount <= 0 {
					out.Issues = append(out.Issues, Exception{e.ID, "check receipt, price or total"})
					break
				}
				bills[e.ID] = len(out.Bills)
				out.Bills = append(out.Bills, BillReview{ID: e.ID, Supplier: o.Supplier, Receipt: e.Parent, Due: e.Due, Total: amount, Tax: e.Tax})
			}
			receipts[e.Parent] -= e.Units
			o.Unbilled -= e.Units
		case "deposit":
			if !vendors[e.Parent] || e.Kobo <= 0 || ref == "" || payments[ref] {
				return Procurement{}, ErrReview
			}
			payments[ref] = true
			if err := accumulate(&out.Deposits, e.Kobo); err != nil {
				return Procurement{}, err
			}
		case "accept", "dispute", "resolve", "payment", "credit", "debit", "reverse":
			id := e.Parent
			if e.Kind == "reverse" {
				if (parent.Kind != "payment" && parent.Kind != "credit" && parent.Kind != "debit") || reversed[id] || !token(e.Reason) {
					return Procurement{}, ErrReview
				}
				reversed[id] = true
				id = parent.Parent
			}
			i, ok := bills[id]
			if !ok {
				return Procurement{}, ErrReview
			}
			b := &out.Bills[i]
			if e.Kind == "accept" {
				if b.Accepted || !authorized(parent.Maker, e.Checker) || !vendors[b.Supplier] {
					return Procurement{}, ErrReview
				}
				b.Accepted = true
				b.Open = b.Total
				break
			}
			if !b.Accepted {
				return Procurement{}, ErrReview
			}
			if e.Kind == "dispute" || e.Kind == "resolve" {
				if b.Disputed == (e.Kind == "dispute") || b.Open == 0 || !token(e.Reason) {
					return Procurement{}, ErrReview
				}
				b.Disputed = !b.Disputed
				break
			}
			if e.Kind == "payment" {
				if b.Disputed || !vendors[b.Supplier] || ref == "" || payments[ref] {
					return Procurement{}, ErrReview
				}
				payments[ref] = true
			}
			amount, increase := e.Kobo, e.Kind == "debit"
			if e.Kind == "reverse" {
				amount, increase = parent.Kobo, parent.Kind != "debit"
			}
			if amount <= 0 || !increase && amount > b.Open {
				return Procurement{}, ErrReview
			}
			if increase {
				if err := accumulate(&b.Open, amount); err != nil {
					return Procurement{}, err
				}
			} else {
				b.Open -= amount
			}
		default:
			return Procurement{}, ErrInput
		}
		seen[e.ID] = e
	}
	now, _ := time.Parse(time.DateOnly, w.AsOf)
	for i := range out.Bills {
		b := &out.Bills[i]
		if !b.Accepted {
			out.Issues = append(out.Issues, Exception{b.ID, "awaiting review"})
			continue
		}
		if accumulate(&out.Outstanding, b.Open) != nil || accumulate(&out.Tax, b.Tax) != nil {
			return Procurement{}, ErrRange
		}
		if b.Disputed {
			out.Disputed += b.Open
		}
		due, _ := time.Parse(time.DateOnly, b.Due)
		if b.Open > 0 {
			b.DaysOverdue = max(0, int((now.Unix()-due.Unix())/86400))
		}
		bucket := 0
		for _, edge := range []int{0, 30, 60, 90} {
			if b.DaysOverdue > edge {
				bucket++
			}
		}
		out.Aging[bucket] += b.Open
	}
	for _, o := range out.Orders {
		if o.Unbilled > 0 {
			out.Issues = append(out.Issues, Exception{o.ID, "accepted quantity still unbilled"})
		}
	}
	var err error
	out.Difference, err = difference(out.Outstanding, control)
	if err != nil {
		return Procurement{}, err
	}
	if err := ctx.Err(); err != nil {
		return Procurement{}, err
	}
	return out, nil
}

// Reject misplaced quantities and monetary fields instead of silently
// ignoring them when a source is classified incorrectly.
func (e PurchaseEvent) validShape() bool {
	if e.Kind != "invoice" && (e.Discount != 0 || e.Tax != 0 || e.Freight != 0 || e.Total != 0 || e.Due != "") {
		return false
	}
	if e.Kind != "supplier" && e.TermDays != 0 {
		return false
	}
	if e.Kind != "request" && (e.Service || e.Item != "" || e.Unit != "") {
		return false
	}
	if e.Kind != "receipt" && e.Kind != "service" && e.Rejected != 0 {
		return false
	}
	switch e.Kind {
	case "request", "invoice":
		return e.Kobo > 0 && e.Units > 0
	case "deposit", "payment", "credit", "debit":
		return e.Units == 0 && e.Kobo > 0
	case "receipt", "return", "service":
		return e.Kobo == 0
	default:
		return e.Units == 0 && e.Kobo == 0
	}
}

// Run the existing single-line matcher on the remaining receipt quantity
// and gross price. Supplements are independently checked by invoiceAmount.
func matchesReceipt(po PurchaseEvent, checker string, d PurchaseEvent, remaining int64, b PurchaseEvent) bool {
	scope := Scope{Property: po.Property, Supplier: po.Parent, PO: po.ID, Line: po.ID, Item: po.Item, Unit: po.Unit}
	order := Order{Scope: scope, Maker: po.Maker, Checker: checker, Units: po.Units, PriceKobo: po.Kobo}
	delivery := Delivery{Scope: scope, GRN: d.ID, Date: d.Date, Accepted: remaining, Rejected: d.Rejected}
	gross, err := ratio(b.Units, b.Kobo, 1, true)
	if err != nil {
		return false
	}
	invoice := Bill{Scope: scope, Source: b.ID, Reference: b.Reference, GRN: d.ID, Date: b.Date, Due: b.Due, Units: b.Units, PriceKobo: b.Kobo, TotalKobo: gross}
	_, err = ReviewOrder(order, b.Date, []Delivery{delivery}, []Bill{invoice}, nil)
	return err == nil
}
