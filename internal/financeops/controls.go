package financeops

import (
	"context"
	"hms/internal/hotel"
	"time"
)

// ReadControls consumes a single authoritative statement snapshot. Access,
// authorized account mappings and freshness must come from the host. Never
// take the property, Hotel handle or chart mapping from report parameters.
type Controls struct {
	State                                          string
	CashOpening, CashClosing, Operating, NetProfit int64
	Suppliers, Deposits, Stock, Assets             *int64
}

func ReadControls(ctx context.Context, h *hotel.Hotel, property string, w ReviewWindow, stockKey, assetKey string) (Controls, error) {
	if h == nil || !w.valid() || property != w.Property || stockKey != "" && stockKey == assetKey || stockKey == "std:supplierahead" {
		return Controls{}, ErrInput
	}
	after := func(d string) string {
		v, _ := time.Parse(time.DateOnly, d)
		return v.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	s, err := h.Statements(ctx, after(w.ClosedThrough), after(w.AsOf))
	if err != nil {
		return Controls{}, err
	}
	if !s.Balanced {
		return Controls{}, ErrReview
	}
	r := Controls{State: s.State, CashOpening: s.CashOpening, CashClosing: s.CashClosing, Operating: s.Operating.Kobo, NetProfit: s.NetProfit.Kobo}
	for _, row := range s.Trial {
		v := row.ClosingKobo
		switch row.Key {
		case "std:suppliers":
			if row.Type != hotel.AccLiability || v == -1<<63 {
				return Controls{}, ErrReview
			}
			v = -v
			r.Suppliers = &v
		case "std:supplierahead":
			r.Deposits = &v
		case stockKey:
			if row.Type != hotel.AccAsset {
				return Controls{}, ErrReview
			}
			r.Stock = &v
		case assetKey:
			if row.Type != hotel.AccFixed {
				return Controls{}, ErrReview
			}
			r.Assets = &v
		}
	}
	// Zero-activity rows are omitted by Statements. An absent mapping or
	// missing row cannot prove a match. Keep it explicitly unavailable.
	return r, nil
}
