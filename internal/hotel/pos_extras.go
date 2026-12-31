package hotel

// POS extras (BACKLOG T22): menu categories, restaurant tables, held
// orders, discounts, split bills and shop sales. The core of the POS is in
// pos.go.
//
// Every payment taken at the POS writes one order_payments row in the same
// transaction (a split bill writes one per method), so the cashier
// close-out (T16) can add up cash by method. Rows are never edited or
// deleted.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// OrderPayment is money taken for an order, by one method.
type OrderPayment struct {
	ID         int64  `json:"id"`
	Method     string `json:"method"`
	AmountKobo int64  `json:"amount_kobo"`
	StaffName  string `json:"staff_name"`
	CreatedAt  string `json:"created_at"`
}

var errOrderDayClosed = &Error{"day_closed", "this order belongs to a day that has been closed, so it can't be changed. " +
	"Correct it with a new order today."}

// orderDayClosed reports whether a closed order's day has been closed
// (decision 4): such an order can't be voided, split again or paid again.
func orderDayClosed(tx *sql.Tx, closedAt string) (bool, error) {
	if closedAt == "" {
		return false, nil
	}
	t, err := time.Parse(time.RFC3339, closedAt)
	if err != nil {
		return false, nil
	}
	var last string
	if err := tx.QueryRow(`SELECT COALESCE(MAX(date), '') FROM day_closes`).Scan(&last); err != nil {
		return false, err
	}
	return last != "" && t.In(lagosLoc).Format(dateLayout) <= last, nil
}

// lagosLoc is the hotels' time zone (as Hotel.Location), for helpers that
// have no Hotel at hand.
var lagosLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Africa/Lagos"); err == nil {
		return loc
	}
	return time.FixedZone("WAT", 3600)
}()

// discountOn is what a discount takes off a subtotal: a fixed amount, or a
// rate in basis points rounded half up, never more than the subtotal.
func discountOn(sub, fixed int64, bp int) int64 {
	d := fixed
	if bp > 0 {
		d = (sub*int64(bp) + 5000) / 10000
	}
	if d > sub {
		d = sub
	}
	if d < 0 {
		d = 0
	}
	return d
}

// orderPayment records money taken for an order (never edited or deleted).
func (h *Hotel) orderPayment(tx *sql.Tx, now time.Time, orderID int64, method string, amount int64, by Actor) error {
	if method != "cash" && method != "pos" && method != "transfer" {
		method = "other"
	}
	shift, err := openShiftOf(tx, by.ID)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO order_payments (order_id, method, amount_kobo, staff_id, staff_name, created_at, shift_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, orderID, method, amount, by.ID, by.Name, ts(now), shift)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	return logChange(tx, now, "order_payments", id)
}

// inHouseBooking finds a booking a bar bill can be charged to.
func inHouseBooking(tx *sql.Tx, bookingRef string) (int64, error) {
	var id int64
	var status string
	if err := tx.QueryRow(`SELECT id, status FROM bookings WHERE ref = ?`, bookingRef).Scan(&id, &status); err != nil {
		return 0, invalid("unknown booking")
	}
	if status != "checked_in" {
		return 0, invalid("only guests who are checked in can charge to their room")
	}
	return id, nil
}

// orderDescription lists what was had, e.g. "Bar: 2× Star, 1× Pepper soup",
// for a room bill. suffix is added at the end (e.g. "(part of a split bill)").
func orderDescription(tx *sql.Tx, orderID int64, suffix string) (string, error) {
	var outlet string
	if err := tx.QueryRow(`SELECT t.name FROM orders o JOIN outlets t ON t.id = o.outlet_id WHERE o.id = ?`, orderID).Scan(&outlet); err != nil {
		return "", err
	}
	rows, err := tx.Query(`SELECT qty, name FROM order_lines WHERE order_id = ? AND voided = 0 ORDER BY id`, orderID)
	if err != nil {
		return "", err
	}
	var parts []string
	for rows.Next() {
		var q int
		var n string
		if err := rows.Scan(&q, &n); err != nil {
			rows.Close()
			return "", err
		}
		parts = append(parts, fmt.Sprintf("%d× %s", q, n))
	}
	rows.Close()
	desc := outlet + ": " + strings.Join(parts, ", ")
	if max := 195 - len(suffix); len(desc) > max {
		desc = desc[:max] + "…"
	}
	if suffix != "" {
		desc += " " + suffix
	}
	return desc, nil
}

// ---- shop and minibar sales ----

const metaNegativeStock = "pos_allow_negative_stock"

// shopStockLeft refuses a shop sale that would take stock below zero,
// unless the hotel allows it.
func shopStockLeft(tx *sql.Tx, department, stockID int64, qty float64, name string) error {
	var allow string
	if err := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, metaNegativeStock).Scan(&allow); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if allow == "1" {
		return nil
	}
	var onHand float64
	var unit string
	if err := tx.QueryRow(`SELECT on_hand, unit FROM stock_items WHERE id = ?`, stockID).Scan(&onHand, &unit); err != nil {
		return err
	}
	onHand, err := departmentLeft(tx, department, stockID)
	if err != nil {
		return err
	}
	if onHand-qty < -1e-9 {
		if onHand <= 0 {
			return &Error{"out_of_stock", fmt.Sprintf("%s is out of stock", name)}
		}
		return &Error{"out_of_stock", fmt.Sprintf("only %s %s of %s left in stock", trimNum(math.Max(onHand, 0)), unit, name)}
	}
	return nil
}

// PosSettings are the hotel's POS choices (kept on the hotel PC).
type PosSettings struct {
	AllowNegativeStock bool `json:"allow_negative_stock"`
}

func (h *Hotel) PosSettings(ctx context.Context) (PosSettings, error) {
	v, err := h.Meta(ctx, metaNegativeStock)
	return PosSettings{AllowNegativeStock: v == "1"}, err
}

func (h *Hotel) SetPosSettings(ctx context.Context, s PosSettings) error {
	v := "0"
	if s.AllowNegativeStock {
		v = "1"
	}
	return h.SetMeta(ctx, metaNegativeStock, v)
}

// ---- menu categories ----

// MenuCategory groups an outlet's menu (Drinks, Food, Shop...).
type MenuCategory struct {
	ID       int64  `json:"id"`
	OutletID int64  `json:"outlet_id"`
	Name     string `json:"name"`
	Sort     int    `json:"sort"`
	Active   bool   `json:"active"`
}

// menuCategoryFor links a menu item to its category inside a write: by id,
// or by the old text name (found or created), and keeps the text in step.
func (h *Hotel) menuCategoryFor(tx *sql.Tx, now time.Time, m *MenuItem) error {
	if m.CategoryID != nil {
		var outlet int64
		if err := tx.QueryRow(`SELECT outlet_id, name FROM menu_categories WHERE id = ?`, *m.CategoryID).Scan(&outlet, &m.Category); err != nil {
			return invalid("unknown category")
		}
		if outlet != m.OutletID {
			return invalid("that category belongs to another bar or restaurant")
		}
		return nil
	}
	if m.Category == "" {
		return nil
	}
	var id int64
	err := tx.QueryRow(`SELECT id FROM menu_categories WHERE outlet_id = ? AND name = ? COLLATE NOCASE`, m.OutletID, m.Category).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		res, err := tx.Exec(`INSERT INTO menu_categories (outlet_id, name, sort, active, updated_at) VALUES (?, ?, 0, 1, ?)`,
			m.OutletID, m.Category, ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if err := logChange(tx, now, "menu_categories", id); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	m.CategoryID = &id
	return nil
}

// SaveMenuCategory adds or changes a category. Renaming it renames it on its
// items too, so reports group them under the new name.
func (h *Hotel) SaveMenuCategory(ctx context.Context, c MenuCategory) (MenuCategory, error) {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 40 {
		return c, invalid("a category needs a name of up to 40 characters")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM outlets WHERE id = ?`, c.OutletID).Scan(&one); err != nil {
			return invalid("that bar or restaurant was not found")
		}
		var clash int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM menu_categories WHERE outlet_id = ? AND name = ? COLLATE NOCASE AND id != ?`,
			c.OutletID, c.Name, c.ID).Scan(&clash); err != nil {
			return err
		}
		if clash > 0 {
			return invalid("this bar or restaurant already has a category called %s", c.Name)
		}
		if c.ID == 0 {
			res, err := tx.Exec(`INSERT INTO menu_categories (outlet_id, name, sort, active, updated_at) VALUES (?, ?, ?, ?, ?)`,
				c.OutletID, c.Name, c.Sort, c.Active, ts(now))
			if err != nil {
				return err
			}
			c.ID, _ = res.LastInsertId()
			return logChange(tx, now, "menu_categories", c.ID)
		}
		var outlet int64
		if err := tx.QueryRow(`SELECT outlet_id FROM menu_categories WHERE id = ?`, c.ID).Scan(&outlet); err != nil {
			return ErrNotFound
		}
		if outlet != c.OutletID {
			return invalid("a category can't move to another bar or restaurant")
		}
		if _, err := tx.Exec(`UPDATE menu_categories SET name = ?, sort = ?, active = ?, updated_at = ? WHERE id = ?`,
			c.Name, c.Sort, c.Active, ts(now), c.ID); err != nil {
			return err
		}
		if err := logChange(tx, now, "menu_categories", c.ID); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id FROM menu_items WHERE category_id = ? AND category != ?`, c.ID, c.Name)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE menu_items SET category = ?, updated_at = ? WHERE id = ?`, c.Name, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "menu_items", id); err != nil {
				return err
			}
		}
		return nil
	})
	return c, err
}

// ListMenuCategories lists categories in their order (outletID 0 = all).
func (h *Hotel) ListMenuCategories(ctx context.Context, outletID int64) ([]MenuCategory, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, outlet_id, name, sort, active FROM menu_categories
		WHERE (? = 0 OR outlet_id = ?) ORDER BY outlet_id, sort, name`, outletID, outletID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MenuCategory{}
	for rows.Next() {
		var c MenuCategory
		if err := rows.Scan(&c.ID, &c.OutletID, &c.Name, &c.Sort, &c.Active); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- restaurant tables ----

// Table is a restaurant table, with its open bill if it has one.
type Table struct {
	ID        int64  `json:"id"`
	OutletID  int64  `json:"outlet_id"`
	Name      string `json:"name"`
	Seats     int    `json:"seats"`
	Active    bool   `json:"active"`
	OrderRef  string `json:"order_ref,omitempty"`
	TotalKobo int64  `json:"total_kobo,omitempty"`
	OpenedAt  string `json:"opened_at,omitempty"` // when its open bill started
	Held      bool   `json:"held,omitempty"`
}

// SaveTable adds or changes a table.
func (h *Hotel) SaveTable(ctx context.Context, t Table) (Table, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || len(t.Name) > 30 {
		return t, invalid("a table needs a name of up to 30 characters")
	}
	if t.Seats < 0 || t.Seats > 100 {
		return t, invalid("seats must be between 0 and 100")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM outlets WHERE id = ?`, t.OutletID).Scan(&one); err != nil {
			return invalid("that bar or restaurant was not found")
		}
		var clash int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM restaurant_tables WHERE outlet_id = ? AND name = ? COLLATE NOCASE AND id != ?`,
			t.OutletID, t.Name, t.ID).Scan(&clash); err != nil {
			return err
		}
		if clash > 0 {
			return invalid("this bar or restaurant already has a table called %s", t.Name)
		}
		if t.ID == 0 {
			res, err := tx.Exec(`INSERT INTO restaurant_tables (outlet_id, name, seats, active, updated_at) VALUES (?, ?, ?, ?, ?)`,
				t.OutletID, t.Name, t.Seats, t.Active, ts(now))
			if err != nil {
				return err
			}
			t.ID, _ = res.LastInsertId()
		} else {
			var outlet int64
			if err := tx.QueryRow(`SELECT outlet_id FROM restaurant_tables WHERE id = ?`, t.ID).Scan(&outlet); err != nil {
				return ErrNotFound
			}
			if outlet != t.OutletID {
				return invalid("a table can't move to another bar or restaurant")
			}
			if _, err := tx.Exec(`UPDATE restaurant_tables SET name = ?, seats = ?, active = ?, updated_at = ? WHERE id = ?`,
				t.Name, t.Seats, t.Active, ts(now), t.ID); err != nil {
				return err
			}
		}
		return logChange(tx, now, "restaurant_tables", t.ID)
	})
	return t, err
}

// ListTables lists an outlet's tables (outletID 0 = all) with their open
// bills.
func (h *Hotel) ListTables(ctx context.Context, outletID int64) ([]Table, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT t.id, t.outlet_id, t.name, t.seats, t.active,
		COALESCE(o.ref, ''), COALESCE(o.total_kobo, 0), COALESCE(o.created_at, ''), COALESCE(o.held, 0)
		FROM restaurant_tables t LEFT JOIN orders o ON o.table_id = t.id AND o.status = 'open'
		WHERE (? = 0 OR t.outlet_id = ?) ORDER BY t.outlet_id, length(t.name), t.name`, outletID, outletID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Table{}
	for rows.Next() {
		var t Table
		if err := rows.Scan(&t.ID, &t.OutletID, &t.Name, &t.Seats, &t.Active, &t.OrderRef, &t.TotalKobo, &t.OpenedAt, &t.Held); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

var errTableBusy = &Error{"table_busy", "this table already has an open bill"}

// freeTable checks, inside a write, that a table of the outlet is active and
// has no open bill (other than order ref).
func freeTable(tx *sql.Tx, outletID, tableID int64, ref string) (string, error) {
	var name string
	var outlet int64
	var active bool
	if err := tx.QueryRow(`SELECT outlet_id, name, active FROM restaurant_tables WHERE id = ?`, tableID).Scan(&outlet, &name, &active); err != nil {
		return "", invalid("unknown table")
	}
	if outlet != outletID || !active {
		return "", invalid("that table isn't in use at this bar or restaurant")
	}
	var busy int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM orders WHERE table_id = ? AND status = 'open' AND ref != ?`, tableID, ref).Scan(&busy); err != nil {
		return "", err
	}
	if busy > 0 {
		return "", errTableBusy
	}
	return name, nil
}

// MoveOrderToTable moves an open bill to another table (tableID 0: none).
func (h *Hotel) MoveOrderToTable(ctx context.Context, ref string, tableID int64) (Order, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, outletID, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var table any
		if tableID != 0 {
			if _, err := freeTable(tx, outletID, tableID, ref); err != nil {
				return err
			}
			table = tableID
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE orders SET table_id = ?, updated_at = ? WHERE id = ?`, table, ts(now), orderID); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// ---- held orders ----

// HoldOrder parks an open bill with a label ("Mr Okafor's tab"). Any till of
// the same outlet can pick it up again with ResumeOrder.
func (h *Hotel) HoldOrder(ctx context.Context, ref, label string) (Order, error) {
	label = strings.TrimSpace(label)
	if label == "" || len(label) > 60 {
		return Order{}, invalid("give the held order a label of up to 60 characters")
	}
	return h.setHeld(ctx, ref, true, label)
}

// ResumeOrder brings a held bill back.
func (h *Hotel) ResumeOrder(ctx context.Context, ref string) (Order, error) {
	return h.setHeld(ctx, ref, false, "")
}

func (h *Hotel) setHeld(ctx context.Context, ref string, held bool, label string) (Order, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var was bool
		if err := tx.QueryRow(`SELECT held FROM orders WHERE id = ?`, orderID).Scan(&was); err != nil {
			return err
		}
		if !held && !was {
			return invalid("this order isn't held")
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE orders SET held = ?, held_label = ?, updated_at = ? WHERE id = ?`,
			held, label, ts(now), orderID); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// ---- discounts ----

// DiscountOrder gives an open bill a discount: a fixed amount (amountKobo)
// or a rate (rateBP, 750 = 7.5%, rounded half up), with a reason. Both 0
// takes the discount off. It is audited. The permission check is the
// caller's (admin only until T15 adds supervisor approval around it).
func (h *Hotel) DiscountOrder(ctx context.Context, ref string, amountKobo int64, rateBP int, reason string, by Actor) (Order, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case amountKobo < 0 || rateBP < 0:
		return Order{}, invalid("a discount can't be negative")
	case amountKobo > 0 && rateBP > 0:
		return Order{}, invalid("give either an amount or a percentage, not both")
	case rateBP > 10000:
		return Order{}, invalid("a discount can't be more than 100%%")
	case (amountKobo > 0 || rateBP > 0) && reason == "":
		return Order{}, invalid("give a reason for the discount")
	case len(reason) > 120:
		return Order{}, invalid("the reason is too long")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var sub int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(qty * price_kobo), 0) FROM order_lines WHERE order_id = ? AND voided = 0`,
			orderID).Scan(&sub); err != nil {
			return err
		}
		if amountKobo > sub {
			return &Error{"too_much", fmt.Sprintf("the discount is more than the bill (%s)", nairaKobo(sub))}
		}
		now := h.now()
		who := by.Name
		if amountKobo == 0 && rateBP == 0 {
			who, reason = "", ""
		}
		if _, err := tx.Exec(`UPDATE orders SET discount_kobo = ?, discount_bp = ?, discount_reason = ?, discount_by = ?, updated_at = ?
			WHERE id = ?`, amountKobo, rateBP, reason, who, ts(now), orderID); err != nil {
			return err
		}
		if err := recalcOrder(tx, h, orderID); err != nil {
			return err
		}
		what := "removed"
		if rateBP > 0 {
			what = fmt.Sprintf("%s%% (%s): %s", trimNum(float64(rateBP)/100), nairaKobo(discountOn(sub, 0, rateBP)), reason)
		} else if amountKobo > 0 {
			what = nairaKobo(amountKobo) + ": " + reason
		}
		return h.auditTx(tx, now, by, "pos_discount", ref, what)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// ---- split bills ----

// LineMove is part of a line moved to a new bill.
type LineMove struct {
	LineID int64 `json:"line_id"`
	Qty    int   `json:"qty"` // 0: the whole line
}

// SplitOrderItems moves chosen lines (or part of a line's quantity) to a new
// open bill at the same outlet, and returns the new bill. Kitchen progress
// and stock already taken stay as they are.
func (h *Hotel) SplitOrderItems(ctx context.Context, ref string, moves []LineMove, by Actor) (Order, error) {
	if len(moves) == 0 || len(moves) > 200 {
		return Order{}, invalid("choose the items to move to the new bill")
	}
	var newRef string
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, outletID, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var label string
		var fixed int64
		var bp int
		if err := tx.QueryRow(`SELECT label, discount_kobo, discount_bp FROM orders WHERE id = ?`, orderID).Scan(&label, &fixed, &bp); err != nil {
			return err
		}
		if fixed > 0 || bp > 0 {
			return invalid("take the discount off before splitting this bill, then give it again on each part")
		}
		type line struct{ qty int }
		lines := map[int64]*line{}
		rows, err := tx.Query(`SELECT id, qty FROM order_lines WHERE order_id = ? AND voided = 0`, orderID)
		if err != nil {
			return err
		}
		left := 0
		for rows.Next() {
			var id int64
			var q int
			rows.Scan(&id, &q)
			lines[id] = &line{q}
			left += q
		}
		rows.Close()
		moving := map[int64]int{}
		for _, m := range moves {
			l, ok := lines[m.LineID]
			if !ok {
				return invalid("an item to move isn't on this bill")
			}
			q := m.Qty
			if q == 0 {
				q = l.qty
			}
			if q < 0 || moving[m.LineID]+q > l.qty {
				return invalid("can't move more than is on the bill")
			}
			moving[m.LineID] += q
			left -= q
		}
		if left <= 0 {
			return invalid("leave at least one item on this bill")
		}
		now := h.now()
		if newRef, err = newCode(tx, "ORD-", "orders"); err != nil {
			return err
		}
		newLabel := strings.TrimSpace(label + " (split)")
		res, err := tx.Exec(`INSERT INTO orders (ref, outlet_id, label, status, staff_id, staff_name, created_at, updated_at)
			VALUES (?, ?, ?, 'open', ?, ?, ?, ?)`, newRef, outletID, newLabel, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		newID, _ := res.LastInsertId()
		if err := logChange(tx, now, "orders", newID); err != nil {
			return err
		}
		for id, q := range moving {
			if q == lines[id].qty {
				if _, err := tx.Exec(`UPDATE order_lines SET order_id = ?, updated_at = ? WHERE id = ?`, newID, ts(now), id); err != nil {
					return err
				}
				if err := logChange(tx, now, "order_lines", id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(`UPDATE order_lines SET qty = qty - ?, updated_at = ? WHERE id = ?`, q, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "order_lines", id); err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO order_lines (order_id, menu_item_id, name, qty, price_kobo, note, kitchen_status, voided,
				created_at, updated_at,started_at,ready_at,served_at,department_id,ingredients) SELECT ?, menu_item_id, name, ?, price_kobo, note, kitchen_status, 0, created_at, ?,started_at,ready_at,served_at,department_id,ingredients
				FROM order_lines WHERE id = ?`, newID, q, ts(now), id)
			if err != nil {
				return err
			}
			nid, _ := res.LastInsertId()
			if err := logChange(tx, now, "order_lines", nid); err != nil {
				return err
			}
		}
		if err := recalcOrder(tx, h, orderID); err != nil {
			return err
		}
		return recalcOrder(tx, h, newID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, newRef)
}

// SplitPart is one part of a bill split by amount: paid by a method, or
// charged to an in-house guest's room (BookingRef).
type SplitPart struct {
	AmountKobo int64  `json:"amount_kobo"`
	Method     string `json:"method,omitempty"`
	BookingRef string `json:"booking_ref,omitempty"`
}

// EqualShares splits a total into n parts; the kobo left over goes to the
// last part.
func EqualShares(total int64, n int) []int64 {
	if n <= 0 {
		return nil
	}
	out := make([]int64, n)
	each := total / int64(n)
	for i := range out {
		out[i] = each
	}
	out[n-1] += total - each*int64(n)
	return out
}

// PaySplit closes an open bill in parts, each paid by its own method or
// charged to a room. Parts with no amounts are equal shares (the kobo left
// over on the last). The amounts must add up to the bill. At most one part
// can go to a room; to charge two rooms, split by items instead.
func (h *Hotel) PaySplit(ctx context.Context, ref string, parts []SplitPart, by Actor) (Order, error) {
	if len(parts) < 2 || len(parts) > 20 {
		return Order{}, invalid("split the bill into 2 to 20 parts")
	}
	rooms := 0
	for _, p := range parts {
		if p.BookingRef != "" {
			rooms++
			continue
		}
		if p.Method == "paystack" || !validMethod(p.Method) {
			return Order{}, invalid("each part is paid by cash, pos, transfer or other, or charged to a room")
		}
	}
	if rooms > 1 {
		return Order{}, invalid("only one part can go on a room bill; split by items to charge two rooms")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var total int64
		if err := tx.QueryRow(`SELECT total_kobo FROM orders WHERE id = ?`, orderID).Scan(&total); err != nil {
			return err
		}
		if total <= 0 {
			return invalid("the order is empty")
		}
		equal := true
		for _, p := range parts {
			if p.AmountKobo != 0 {
				equal = false
			}
		}
		if equal {
			for i, a := range EqualShares(total, len(parts)) {
				parts[i].AmountKobo = a
			}
		}
		var sum int64
		for _, p := range parts {
			if p.AmountKobo <= 0 {
				return invalid("each part must be more than ₦0")
			}
			sum += p.AmountKobo
		}
		if sum != total {
			return &Error{"wrong_total", fmt.Sprintf("the parts add up to %s but the bill is %s", nairaKobo(sum), nairaKobo(total))}
		}
		now := h.now()
		if err := h.dayOpen(tx, now); err != nil {
			return err
		}
		var booking any
		var charged int64
		methods := map[string]bool{}
		for _, p := range parts {
			if p.BookingRef == "" {
				methods[p.Method] = true
				if err := h.orderPayment(tx, now, orderID, p.Method, p.AmountKobo, by); err != nil {
					return err
				}
				continue
			}
			bookingID, err := inHouseBooking(tx, p.BookingRef)
			if err != nil {
				return err
			}
			desc, err := orderDescription(tx, orderID, fmt.Sprintf("(part of a bill of %s)", nairaKobo(total)))
			if err != nil {
				return err
			}
			// Keep the order's ORD- reference (decision 5).
			if err := h.insertLine(tx, now, bookingID, FolioLine{Kind: "charge", Description: desc, AmountKobo: p.AmountKobo,
				Reference: ref}, by); err != nil {
				return err
			}
			booking, charged = bookingID, p.AmountKobo
		}
		status, method := "paid", "split"
		if len(methods) == 1 && charged == 0 {
			for m := range methods {
				method = m
			}
		}
		if _, err := tx.Exec(`UPDATE orders SET status = ?, method = ?, booking_id = ?, charged_kobo = ?, held = 0, closed_at = ?,
			updated_at = ? WHERE id = ?`, status, method, booking, charged, ts(now), ts(now), orderID); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// logBackfills writes to the change log, once, the rows a migration filled
// in for existing data (T22's categories and payments), so the VPS copy
// ends up with exactly the hotel's rows.
func (h *Hotel) logBackfills() error {
	db := h.db
	const key = "logged_pos_extras_backfill"
	var done string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&done); err == nil {
		return nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := h.now()
	for _, q := range []struct{ table, sql string }{
		{"menu_categories", `SELECT id FROM menu_categories ORDER BY id`},
		{"menu_items", `SELECT id FROM menu_items WHERE category_id IS NOT NULL ORDER BY id`},
		{"order_payments", `SELECT id FROM order_payments ORDER BY id`},
		{"orders", `SELECT id FROM orders WHERE subtotal_kobo != 0 OR charged_kobo != 0 ORDER BY id`},
	} {
		rows, err := tx.Query(q.sql)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		for _, id := range ids {
			if err := logChange(tx, now, q.table, id); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta (key, value) VALUES (?, '1')`, key); err != nil {
		return err
	}
	return tx.Commit()
}

// nairaKobo is nairaText with the kobo when there are any: ₦1,543.13.
func nairaKobo(kobo int64) string {
	if kobo%100 == 0 {
		return nairaText(kobo)
	}
	return fmt.Sprintf("%s.%02d", nairaText(kobo), kobo%100)
}
