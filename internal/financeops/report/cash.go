package report

import (
	"math/big"
	"sort"
	"time"
)

// Scenario carries the approved assumptions revision and the instant the
// pipeline was observed. Complete means every expected input feed arrived.
type Scenario struct {
	Period
	Name, Revision, ObservedAt string
	OpeningKobo                *int64
	Complete                   bool
}

type CashItem struct {
	Property, Source, Date, Revision string
	Estimated                        bool
	Kobo                             *int64
}

type CashDay struct {
	Date                                   string
	KnownConfirmedKobo, KnownEstimatedKobo int64
	ProjectedCloseKobo                     *int64
	HasUnknown                             bool
}

type Projection struct {
	Scenario
	Days           []CashDay
	UnknownSources []string
	EndKobo        *int64
}

type daily struct {
	confirmed, estimated big.Int
	missing              bool
}

func sameValue(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// Forecast projects signed NGN receipts and payments, never earnings.
// The host must select a bounded input window. One source means one cash
// instalment. A changed revision needs a new scenario, never an extra leg.
func Forecast(s Scenario, items []CashItem) (Projection, error) {
	if !s.Period.valid() || s.Name == "" || s.Revision == "" {
		return Projection{}, ErrScope
	}
	if _, err := time.Parse(time.RFC3339, s.ObservedAt); err != nil {
		return Projection{}, ErrSource
	}
	out := Projection{Scenario: s}
	known := s.Complete && s.OpeningKobo != nil
	var balance big.Int
	if s.OpeningKobo != nil {
		opening := *s.OpeningKobo
		out.OpeningKobo = &opening
		balance.SetInt64(opening)
	}
	seen := make(map[string]CashItem)
	days := make(map[string]*daily)
	for _, item := range items {
		if item.Property != s.Property || item.Date < s.From || item.Date >= s.To {
			return Projection{}, ErrScope
		}
		if _, err := time.Parse(time.DateOnly, item.Date); err != nil || item.Source == "" || item.Revision == "" {
			return Projection{}, ErrSource
		}
		if prior, ok := seen[item.Source]; ok {
			if prior.Date != item.Date || prior.Revision != item.Revision || prior.Estimated != item.Estimated || !sameValue(prior.Kobo, item.Kobo) {
				return Projection{}, ErrSource
			}
			continue
		}
		seen[item.Source] = item
		d := days[item.Date]
		if d == nil {
			d = &daily{}
			days[item.Date] = d
		}
		if item.Kobo == nil {
			d.missing = true
			out.UnknownSources = append(out.UnknownSources, item.Source)
		} else if item.Estimated {
			d.estimated.Add(&d.estimated, big.NewInt(*item.Kobo))
		} else {
			d.confirmed.Add(&d.confirmed, big.NewInt(*item.Kobo))
		}
	}
	sort.Strings(out.UnknownSources)
	dates := make([]string, 0, len(days))
	for date := range days {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	for _, date := range dates {
		d := days[date]
		if !d.confirmed.IsInt64() || !d.estimated.IsInt64() {
			return Projection{}, ErrAmount
		}
		row := CashDay{Date: date, HasUnknown: d.missing, KnownConfirmedKobo: d.confirmed.Int64(), KnownEstimatedKobo: d.estimated.Int64()}
		known = known && !d.missing
		if known {
			balance.Add(&balance, &d.confirmed)
			balance.Add(&balance, &d.estimated)
			if !balance.IsInt64() {
				return Projection{}, ErrAmount
			}
			closeKobo := balance.Int64()
			row.ProjectedCloseKobo = &closeKobo
		}
		out.Days = append(out.Days, row)
	}
	if known {
		end := balance.Int64()
		out.EndKobo = &end
	}
	return out, nil
}
