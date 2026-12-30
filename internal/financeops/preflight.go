package financeops

import (
	"context"

	"hms/internal/hotel"
)

// PurchaseReview holds one supplier document for a single accepted order
// line. The caller must load the order, other invoices and reviewed mapping
// from the authenticated hotel. A booked expense cannot be imported here.
type PurchaseReview struct {
	Order
	Deliveries []Delivery
	Prior      []Bill
	Invoice    Bill
	Department string
	DebitKey   string
}

// PreviewPurchase checks a new single-line invoice against goods received
// and the existing chart. No expense, stock, payment or journal is saved.
// The binding and authorization come from the session, never from the bill.
// The preview is deliberately limited to the first revision on its own date.
func PreviewPurchase(ctx context.Context, h *hotel.Hotel, property string, p PurchaseReview) (hotel.Journal, error) {
	b := p.Invoice
	if property == "" || p.Property != property || p.Department == "" || p.DebitKey == "" || b.Scope != p.Scope {
		return hotel.Journal{}, ErrInput
	}
	for _, prior := range p.Prior {
		if prior.Source == b.Source {
			return hotel.Journal{}, ErrConflict
		}
		if prior.Date > b.Date {
			return hotel.Journal{}, ErrReview
		}
	}
	bills := append(p.Prior[:len(p.Prior):len(p.Prior)], b)
	if _, err := ReviewOrder(p.Order, b.Date, p.Deliveries, bills, nil); err != nil {
		return hotel.Journal{}, err
	}
	chart, err := h.LedgerAccounts(ctx)
	if err != nil {
		return hotel.Journal{}, err
	}
	allowed := false
	for _, a := range chart {
		if a.Key == p.DebitKey && a.Active {
			allowed = a.Type == hotel.AccExpense || a.Type == hotel.AccCost || a.Type == hotel.AccAsset && a.Custom
		}
	}
	if !allowed {
		return hotel.Journal{}, ErrReview
	}
	event := hotel.AccountingEventV1{
		Source:         hotel.AccountingSourceV1{Property: property, Domain: "payables", ID: b.Source, Revision: 1},
		BusinessDate:   b.Date,
		EffectiveDate:  b.Date,
		Currency:       "NGN",
		Mapping:        "v1",
		Department:     p.Department,
		CounterpartyID: p.Supplier,
		Lines: []hotel.AccountingLineV1{
			{Key: p.DebitKey, Kobo: b.TotalKobo},
			{Key: "std:suppliers", Kobo: -b.TotalKobo},
		},
	}
	return h.ProjectAccountingV1(ctx, property, event)
}
