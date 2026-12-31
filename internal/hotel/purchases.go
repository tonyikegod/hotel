package hotel

// Orders to suppliers (T223): what was ordered, what came, and what was
// billed, side by side. An order and a delivery are not money: only the
// supplier's bill is in the books (parties.go). A bill for more than what
// came needs a reason, which the person approving it sees.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// PurchaseLine is one thing ordered. Quantities are thousandths.
type PurchaseLine struct {
	ID          int64  `json:"id"`
	StockItemID int64  `json:"stock_item_id"`
	Name        string `json:"name"`
	Unit        string `json:"unit"`
	Qty         int64  `json:"qty"`
	PriceKobo   int64  `json:"price_kobo"`
	Got         int64  `json:"got"`
}

// Purchase is an order to a supplier.
type Purchase struct {
	ID           int64          `json:"id"`
	PartyID      int64          `json:"party_id"`
	Party        string         `json:"party"`
	Number       string         `json:"number"`
	Status       string         `json:"status"`
	Account      string         `json:"account"`
	Memo         string         `json:"memo"`
	WantedOn     string         `json:"wanted_on"`
	CreatedBy    int64          `json:"created_by"`
	CreatedName  string         `json:"created_name"`
	ApprovedName string         `json:"approved_name"`
	EndReason    string         `json:"end_reason"`
	EndName      string         `json:"end_name"`
	CreatedAt    string         `json:"created_at"`
	Lines        []PurchaseLine `json:"lines"`

	OrderedKobo int64 `json:"ordered_kobo"`
	GotKobo     int64 `json:"got_kobo"`    // what came, at the order's prices
	BilledKobo  int64 `json:"billed_kobo"` // their bills less credits, also those waiting for approval
}

// lineValue is qty thousandths at a price for one, to the nearest kobo.
func lineValue(qty, price int64) (int64, error) {
	if qty != 0 && price > math.MaxInt64/2/abs64(qty) {
		return 0, invalid("a quantity or price is too large; check the numbers")
	}
	v := abs64(qty) * price
	v = (v + 500) / 1000
	if qty < 0 {
		v = -v
	}
	return v, nil
}

func (p *Purchase) add() error {
	p.OrderedKobo, p.GotKobo = 0, 0
	for _, l := range p.Lines {
		a, err := lineValue(l.Qty, l.PriceKobo)
		if err != nil {
			return err
		}
		b, err := lineValue(l.Got, l.PriceKobo)
		if err != nil {
			return err
		}
		if p.OrderedKobo+a > maxPartyKobo || p.GotKobo+b > maxPartyKobo {
			return invalid("the order comes to too much; check the numbers")
		}
		p.OrderedKobo, p.GotKobo = p.OrderedKobo+a, p.GotKobo+b
	}
	return nil
}

const purchaseCols = `SELECT o.id, o.party_id, p.name, o.number, o.status, o.account, o.memo, o.wanted_on, o.created_by, o.created_name, o.approved_name,
	o.end_reason, o.end_name, o.created_at, (SELECT COALESCE(SUM(CASE kind WHEN 'credit' THEN -kobo ELSE kobo END), 0) FROM party_docs d
		WHERE d.order_id = o.id AND d.kind IN ('bill','credit') AND d.status IN ('waiting','approved'))`

func scanPurchase(s interface{ Scan(...any) error }) (Purchase, error) {
	p := Purchase{Lines: []PurchaseLine{}}
	err := s.Scan(&p.ID, &p.PartyID, &p.Party, &p.Number, &p.Status, &p.Account, &p.Memo, &p.WantedOn, &p.CreatedBy, &p.CreatedName, &p.ApprovedName,
		&p.EndReason, &p.EndName, &p.CreatedAt, &p.BilledKobo)
	return p, err
}

func fillPurchase(q queryer, p *Purchase) error {
	rows, err := q.Query(`SELECT l.id, l.stock_item_id, l.name, l.unit, l.qty, l.price_kobo, (SELECT COALESCE(SUM(r.qty), 0) FROM purchase_receipts r WHERE r.line_id = l.id)
		FROM purchase_lines l WHERE l.order_id = ? ORDER BY l.id`, p.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var l PurchaseLine
		if err := rows.Scan(&l.ID, &l.StockItemID, &l.Name, &l.Unit, &l.Qty, &l.PriceKobo, &l.Got); err != nil {
			return err
		}
		p.Lines = append(p.Lines, l)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return p.add()
}

func loadPurchase(q queryer, id int64) (Purchase, error) {
	p, err := scanPurchase(q.QueryRow(purchaseCols+` FROM purchase_orders o JOIN ledger_parties p ON p.id = o.party_id WHERE o.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	return p, fillPurchase(q, &p)
}

// Purchase reads one order.
func (h *Hotel) Purchase(ctx context.Context, id int64) (Purchase, error) {
	return loadPurchase(h.db, id)
}

// Purchases lists orders, those to act on first; party 0 is every supplier.
func (h *Hotel) Purchases(ctx context.Context, party int64, page, size int) (Paged[Purchase], error) {
	out, err := onePage(ctx, h.db, purchaseCols, `FROM purchase_orders o JOIN ledger_parties p ON p.id = o.party_id`, `(o.party_id = ?1 OR ?1 = 0)`,
		`CASE o.status WHEN 'waiting' THEN 0 WHEN 'approved' THEN 1 ELSE 2 END, o.id DESC`, []any{party}, page, size,
		func(rows *sql.Rows) (Purchase, error) { return scanPurchase(rows) })
	for i := range out.Items {
		if err == nil {
			err = fillPurchase(h.db, &out.Items[i])
		}
	}
	return out, err
}

// OrderGoods writes an order down. It can be received once it is approved.
func (h *Hotel) OrderGoods(ctx context.Context, o Purchase, request string, approve, mayApprove bool, by Actor) (Purchase, error) {
	o.Memo = strings.TrimSpace(o.Memo)
	if len(o.Memo) > 200 || len(request) > 64 {
		return o, invalid("the note is too long")
	}
	if len(o.Lines) == 0 || len(o.Lines) > 100 {
		return o, invalid("an order has from 1 to 100 lines")
	}
	if _, err := time.Parse(dateLayout, o.WantedOn); o.WantedOn != "" && err != nil {
		return o, invalid("choose the day it is wanted")
	}
	var id int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		if request != "" {
			err := tx.QueryRow(`SELECT id FROM purchase_orders WHERE request_id = ?`, request).Scan(&id)
			if err == nil || !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		p, err := h.party(tx, o.PartyID)
		if err != nil {
			return err
		}
		if p.Kind != "supplier" {
			return invalid("choose a supplier")
		}
		// The same accounts as their bill can go to.
		probe := NewPartyDoc{PartyDoc: PartyDoc{Kind: "bill", Date: h.Today(), Kobo: 1, Account: o.Account}}
		if err := h.checkDoc(tx, p, &probe); err != nil {
			return err
		}
		for i := range o.Lines {
			l := &o.Lines[i]
			l.Got = 0
			l.Name, l.Unit = strings.TrimSpace(l.Name), strings.TrimSpace(l.Unit)
			if l.StockItemID != 0 {
				err := tx.QueryRow(`SELECT name, unit FROM stock_items WHERE id = ? AND active = 1`, l.StockItemID).Scan(&l.Name, &l.Unit)
				if errors.Is(err, sql.ErrNoRows) {
					return invalid("line %d: that isn't in the store's list", i+1)
				}
				if err != nil {
					return err
				}
			}
			switch {
			case l.Name == "" || len(l.Name) > 120 || len(l.Unit) > 30:
				return invalid("say what line %d is", i+1)
			case l.Qty <= 0 || l.Qty > 1_000_000_000:
				return invalid("line %d needs a quantity", i+1)
			case l.PriceKobo < 0 || l.PriceKobo > maxPartyKobo:
				return invalid("check the price on line %d", i+1)
			}
		}
		if err := o.add(); err != nil {
			return err
		}
		now, start := h.now(), "PO-"+h.Today()[:4]+"-"
		var n int64
		if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(number, 9) AS INTEGER)), 0) FROM purchase_orders WHERE number LIKE ?`, start+"%").Scan(&n); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO purchase_orders (party_id, number, status, account, memo, wanted_on, created_by, created_name, request_id, created_at, updated_at)
			VALUES (?, ?, 'waiting', ?, ?, ?, ?, ?, ?, ?, ?)`, o.PartyID, fmt.Sprintf("%s%04d", start, n+1), o.Account, o.Memo, o.WantedOn, by.ID, by.Name, request, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "purchase_orders", id); err != nil {
			return err
		}
		for _, l := range o.Lines {
			res, err := tx.Exec(`INSERT INTO purchase_lines (order_id, stock_item_id, name, unit, qty, price_kobo) VALUES (?, ?, ?, ?, ?, ?)`,
				id, l.StockItemID, l.Name, l.Unit, l.Qty, l.PriceKobo)
			if err != nil {
				return err
			}
			line, _ := res.LastInsertId()
			if err := logChange(tx, now, "purchase_lines", line); err != nil {
				return err
			}
		}
		if approve && mayApprove {
			return h.approvePurchase(tx, id, by)
		}
		return nil
	})
	if err != nil {
		return o, err
	}
	return loadPurchase(h.db, id)
}

// ApprovePurchase lets an order go to the supplier.
func (h *Hotel) ApprovePurchase(ctx context.Context, id int64, by Actor) (Purchase, error) {
	if err := h.write(ctx, func(tx *sql.Tx) error { return h.approvePurchase(tx, id, by) }); err != nil {
		return Purchase{}, err
	}
	return loadPurchase(h.db, id)
}

func (h *Hotel) approvePurchase(tx *sql.Tx, id int64, by Actor) error {
	o, err := loadPurchase(tx, id)
	if err != nil {
		return err
	}
	if o.Status != "waiting" {
		return &Error{"bad_state", o.Number + " is already " + o.Status}
	}
	set, err := ledgerSettings(tx)
	if err != nil {
		return err
	}
	if set.TwoPeople && o.CreatedBy == by.ID {
		return &Error{"not_allowed", "somebody else has to approve what you wrote"}
	}
	now := h.now()
	if _, err := tx.Exec(`UPDATE purchase_orders SET status = 'approved', approved_name = ?, approved_at = ?, updated_at = ? WHERE id = ?`, by.Name, ts(now), ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "purchase_orders", id)
}

// EndPurchase refuses an order nobody approved, or closes one: what hasn't
// come isn't coming.
func (h *Hotel) EndPurchase(ctx context.Context, id int64, reason string, by Actor) (Purchase, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 200 {
		return Purchase{}, invalid("give a short reason")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		o, err := loadPurchase(tx, id)
		if err != nil {
			return err
		}
		status := map[string]string{"waiting": "refused", "approved": "closed"}[o.Status]
		if status == "" {
			return &Error{"bad_state", o.Number + " is already " + o.Status}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE purchase_orders SET status = ?, end_reason = ?, end_name = ?, updated_at = ? WHERE id = ?`, status, reason, by.Name, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "purchase_orders", id)
	})
	if err != nil {
		return Purchase{}, err
	}
	return loadPurchase(h.db, id)
}

// GoodsCame is how much of one line came, in thousandths; below zero it was
// sent back.
type GoodsCame struct {
	Line int64 `json:"line"`
	Qty  int64 `json:"qty"`
}

// ReceiveGoods notes a delivery. What the store holds goes into its count in
// the same step.
func (h *Hotel) ReceiveGoods(ctx context.Context, id int64, came []GoodsCame, note string, by Actor) (Purchase, error) {
	note = strings.TrimSpace(note)
	if len(note) > 200 || len(came) == 0 || len(came) > 100 {
		return Purchase{}, invalid("say what came")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		o, err := loadPurchase(tx, id)
		if err != nil {
			return err
		}
		if o.Status != "approved" {
			return &Error{"bad_state", o.Number + " is " + map[string]string{"waiting": "not approved yet", "refused": "refused", "closed": "closed"}[o.Status]}
		}
		now := h.now()
		for _, c := range came {
			var l *PurchaseLine
			for i := range o.Lines {
				if o.Lines[i].ID == c.Line {
					l = &o.Lines[i]
				}
			}
			switch {
			case l == nil:
				return invalid("that line isn't on this order")
			case c.Qty == 0:
				return invalid("say how much of %s came", l.Name)
			case c.Qty > l.Qty-l.Got:
				return &Error{"too_much", fmt.Sprintf("only %s %s of %s are still to come. Order the rest first", trimNum(float64(l.Qty-l.Got)/1000), l.Unit, l.Name)}
			case c.Qty < -l.Got:
				return &Error{"too_much", fmt.Sprintf("only %s %s of %s came", trimNum(float64(l.Got)/1000), l.Unit, l.Name)}
			case c.Qty < 0 && note == "":
				return invalid("say why it is sent back")
			}
			before, err := lineValue(l.Got, l.PriceKobo)
			if err != nil {
				return err
			}
			l.Got += c.Qty
			value, err := lineValue(l.Got, l.PriceKobo)
			if err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO purchase_receipts (line_id, qty, note, staff_name, created_at) VALUES (?, ?, ?, ?, ?)`, l.ID, c.Qty, note, by.Name, ts(now))
			if err != nil {
				return err
			}
			rid, _ := res.LastInsertId()
			if err := logChange(tx, now, "purchase_receipts", rid); err != nil {
				return err
			}
			if l.StockItemID != 0 {
				kind, why := "receive", "From "+o.Party
				if c.Qty < 0 {
					kind, why = "issue", "Sent back to "+o.Party+": "+note
				}
				move, err := h.departmentMoved(tx, now, 1, l.StockItemID, float64(c.Qty)/1000, kind, why, o.Number, by)
				if err != nil {
					return err
				}
				// The order's price is what it cost, all deliveries of a line
				// together to the kobo (stockvalue.go).
				if err := h.costOf(tx, now, move, value-before, "order", o.Number, by); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return Purchase{}, err
	}
	return loadPurchase(h.db, id)
}

// matchOrder compares a supplier's bill or credit with the order it is for.
// It says how it differs, for the person who approves it; a bill for more
// than what came needs a reason.
func (h *Hotel) matchOrder(tx *sql.Tx, d *NewPartyDoc) (string, error) {
	if d.OrderID == 0 {
		return "", nil
	}
	if d.Kind != "bill" && d.Kind != "credit" {
		return "", invalid("only a bill or a credit note belongs to an order")
	}
	o, err := loadPurchase(tx, d.OrderID)
	if err != nil {
		return "", err
	}
	if o.PartyID != d.PartyID || o.Status != "approved" && o.Status != "closed" {
		return "", invalid("choose an approved order of this supplier")
	}
	billed := o.BilledKobo
	if d.Kind == "bill" {
		billed += d.Kobo
	} else {
		billed -= d.Kobo
	}
	over := billed - o.GotKobo
	switch {
	case over > 0 && d.Kind == "bill":
		if d.Memo == "" {
			return "", &Error{"not_received", fmt.Sprintf("goods worth %s came on %s, and with this its bills come to %s. Say why in the details, such as transport or VAT",
				nairaText(o.GotKobo), o.Number, nairaText(billed))}
		}
		return nairaText(over) + " more than what came on " + o.Number, nil
	case over < 0:
		return nairaText(-over) + " of what came on " + o.Number + " isn't billed yet", nil
	}
	return "Agrees with what came on " + o.Number, nil
}
