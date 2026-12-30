package hotel

import (
	"context"
	"math"
	"regexp"
	"time"
)

// AccountingSourceV1 identifies a domain record, never a guest or bank reference.
type AccountingSourceV1 struct {
	Property, Domain, ID string
	Revision             int64
}

type AccountingEventV1 struct {
	Source                                              AccountingSourceV1
	BusinessDate, EffectiveDate, Currency, Mapping      string
	Department, CounterpartyID, SettlementID, TaxRuleID string
	Lines                                               []AccountingLineV1
}

type AccountingLineV1 struct {
	Key  string
	Kobo int64
}

var accountingTokenV1 = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ProjectAccountingV1 is a read-only preflight. property must come from the
// authenticated hotel binding, never from the event or a request parameter.
// A future writer must repeat all checks inside its own transaction.
func (h *Hotel) ProjectAccountingV1(ctx context.Context, property string, e AccountingEventV1) (Journal, error) {
	s := e.Source
	if property != s.Property || !accountingTokenV1.MatchString(property) || !accountingTokenV1.MatchString(s.ID) || s.Revision < 1 || e.Currency != "NGN" || e.Mapping != "v1" {
		return Journal{}, invalid("check the property, record, revision, currency and mapping")
	}
	for _, id := range []string{e.Department, e.CounterpartyID, e.SettlementID, e.TaxRuleID} {
		if id != "" && !accountingTokenV1.MatchString(id) {
			return Journal{}, invalid("use an opaque accounting reference")
		}
	}
	if _, err := time.Parse(dateLayout, e.BusinessDate); err != nil || e.BusinessDate < "2000-01-01" || e.BusinessDate > e.EffectiveDate || len(e.Lines) > maxJournalLines {
		return Journal{}, invalid("check the source date and number of lines")
	}
	j := Journal{Date: e.EffectiveDate, Kind: "general", Memo: s.Domain}
	switch s.Domain {
	case "settlement", "cash-transfer":
		j.Kind = "transfer"
	case "payables", "inventory", "assets", "payroll", "receivables", "petty-cash":
	default:
		return Journal{}, invalid("unsupported accounting source")
	}
	for _, l := range e.Lines {
		if l.Key == "guests" {
			return Journal{}, invalid("use the booking folio for guest entries")
		}
		j.Lines = append(j.Lines, JournalLine{Key: l.Key, Kobo: l.Kobo})
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return Journal{}, err
	}
	defer tx.Rollback()
	if err = monthOpen(tx, j.Date); err != nil {
		return Journal{}, err
	}
	j.TotalKobo, err = h.checkJournal(tx, &j)
	if err != nil {
		return Journal{}, err
	}
	return j, nil
}

// Check each side separately. A wrapped signed net can look exactly balanced.
func entryDifference(lines []JournalLine) (int64, error) {
	var debit, credit int64
	for _, l := range lines {
		k := l.Kobo
		if k > 0 {
			if debit > math.MaxInt64-k {
				return 0, invalid("journal debits exceed the kobo limit")
			}
			debit += k
		} else {
			if k == math.MinInt64 || credit > math.MaxInt64+k {
				return 0, invalid("journal credits exceed the kobo limit")
			}
			credit -= k
		}
	}
	return debit - credit, nil
}

// SettlementV1 takes verified components only. No fee schedule is inferred.
func SettlementV1(clearingKey string, gross, net, fee int64) ([]AccountingLineV1, error) {
	if (clearingKey != "pos" && clearingKey != "paystack") || gross <= 0 || gross > maxLineKobo || net <= 0 || net > gross || fee != gross-net {
		return nil, invalid("check clearing, gross, bank payout and fee")
	}
	lines := []AccountingLineV1{{"transfer", net}, {clearingKey, -gross}}
	if fee != 0 {
		lines = append(lines, AccountingLineV1{"exp:payment charges", fee})
	}
	return lines, nil
}
