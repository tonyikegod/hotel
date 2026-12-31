package hotel

import (
	"context"
	"database/sql"
	"time"
)

// UnbilledOrder is an order whose bills and deliveries differ.
type UnbilledOrder struct {
	ID         int64  `json:"id"`
	Number     string `json:"number"`
	Party      string `json:"party"`
	Since      string `json:"since"` // the first delivery; "": nothing came
	GotKobo    int64  `json:"got_kobo"`
	BilledKobo int64  `json:"billed_kobo"`
	DiffKobo   int64  `json:"diff_kobo"` // more than 0: came, no bill yet
}

// Unbilled is what came and wasn't billed, and what was billed and didn't
// come, at the end of a day.
type Unbilled struct {
	AsOf       string          `json:"as_of"`
	Rows       []UnbilledOrder `json:"rows"`
	NotBilled  int64           `json:"not_billed_kobo"`
	NotCome    int64           `json:"not_come_kobo"`
	OrderedYet int64           `json:"ordered_kobo"` // approved orders still to come, today
}

// Unbilled compares deliveries with approved bills, order by order, at the
// end of day asOf. An accountant adds what came without a bill to a month
// that closes; nothing here is written in the books.
func (h *Hotel) Unbilled(ctx context.Context, asOf string) (Unbilled, error) {
	if _, err := time.Parse(dateLayout, asOf); err != nil || asOf > h.Today() {
		return Unbilled{}, invalid("choose a day up to today")
	}
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return Unbilled{}, err
	}
	defer tx.Rollback()
	return h.unbilled(tx, asOf)
}

func (h *Hotel) unbilled(tx *sql.Tx, asOf string) (Unbilled, error) {
	out := Unbilled{AsOf: asOf, Rows: []UnbilledOrder{}}
	end, _ := h.dayBoundsUTC(addDays(asOf, 1))
	rows, err := tx.Query(`WITH came AS (SELECT line_id, SUM(qty) qty, MIN(created_at) first FROM purchase_receipts WHERE created_at < ?1 GROUP BY line_id),
			billed AS (SELECT order_id, SUM(CASE kind WHEN 'credit' THEN -kobo ELSE kobo END) kobo FROM party_docs
				WHERE order_id != 0 AND kind IN ('bill','credit') AND status = 'approved' AND date <= ?2 GROUP BY order_id)
		SELECT o.id, o.number, p.name, o.status, l.qty, l.price_kobo, COALESCE(c.qty, 0), COALESCE(c.first, ''), COALESCE(b.kobo, 0)
		FROM purchase_orders o JOIN ledger_parties p ON p.id = o.party_id JOIN purchase_lines l ON l.order_id = o.id
		LEFT JOIN came c ON c.line_id = l.id LEFT JOIN billed b ON b.order_id = o.id ORDER BY o.id, l.id`, end, asOf)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var now UnbilledOrder
	put := func() {
		if now.DiffKobo = now.GotKobo - now.BilledKobo; now.DiffKobo == 0 {
			return
		}
		if now.Since != "" {
			now.Since = h.localDate(now.Since)
		}
		out.Rows = append(out.Rows, now)
		out.NotBilled += max(0, now.DiffKobo)
		out.NotCome += max(0, -now.DiffKobo)
	}
	for rows.Next() {
		var o UnbilledOrder
		var status, first string
		var qty, price, got int64
		if err := rows.Scan(&o.ID, &o.Number, &o.Party, &status, &qty, &price, &got, &first, &o.BilledKobo); err != nil {
			return out, err
		}
		if o.ID != now.ID {
			put()
			now = o
		}
		k, err := lineValue(got, price)
		if err != nil {
			return out, err
		}
		now.GotKobo += k
		if first != "" && (now.Since == "" || first < now.Since) {
			now.Since = first
		}
		if status == "approved" {
			all, err := lineValue(qty, price)
			if err != nil {
				return out, err
			}
			out.OrderedYet += max(0, all-k)
		}
	}
	put()
	return out, rows.Err()
}
