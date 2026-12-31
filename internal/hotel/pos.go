package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Outlet is a place that sells: bar, restaurant...
type Outlet struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
}

// MenuItem is something an outlet sells.
type MenuItem struct {
	Recipe      []Ingredient `json:"recipe,omitempty"`
	ID          int64        `json:"id"`
	OutletID    int64        `json:"outlet_id"`
	Name        string       `json:"name"`
	Category    string       `json:"category"`
	CategoryID  *int64       `json:"category_id"`
	PriceKobo   int64        `json:"price_kobo"`
	Kitchen     bool         `json:"kitchen"`
	StockItemID *int64       `json:"stock_item_id"`
	StockQty    float64      `json:"stock_qty"`
	// Shop is a shop or minibar item, sold straight from stock (T22).
	Shop   bool `json:"shop"`
	Active bool `json:"active"`
}

// Order is a bar or restaurant bill.
type Order struct {
	RoomService   bool   `json:"room_service"`
	BrowserTicket string `json:"browser_ticket,omitempty"`
	ID            int64  `json:"id"`
	Ref           string `json:"ref"`
	OutletID      int64  `json:"outlet_id"`
	Outlet        string `json:"outlet"`
	Label         string `json:"label"`
	Status        string `json:"status"`
	TotalKobo     int64  `json:"total_kobo"`
	// T22: the lines before any discount, the discount, and the table.
	SubtotalKobo   int64          `json:"subtotal_kobo"`
	DiscountKobo   int64          `json:"discount_kobo"` // what the discount takes off
	DiscountBP     int            `json:"discount_bp,omitempty"`
	DiscountReason string         `json:"discount_reason,omitempty"`
	DiscountBy     string         `json:"discount_by,omitempty"`
	ChargedKobo    int64          `json:"charged_kobo"` // on a room bill
	TableID        *int64         `json:"table_id"`
	TableName      string         `json:"table_name,omitempty"`
	Held           bool           `json:"held"`
	HeldLabel      string         `json:"held_label,omitempty"`
	Payments       []OrderPayment `json:"payments"`
	Method         string         `json:"method,omitempty"`
	BookingRef     string         `json:"booking_ref,omitempty"`
	RoomNumber     string         `json:"room_number,omitempty"`
	GuestName      string         `json:"guest_name,omitempty"`
	StaffName      string         `json:"staff_name"`
	CreatedAt      string         `json:"created_at"`
	ClosedAt       string         `json:"closed_at,omitempty"`
	Lines          []OrderLine    `json:"lines"`
}

// OrderLine is one item on an order.
type OrderLine struct {
	StartedAt    string `json:"started_at,omitempty"`
	ReadyAt      string `json:"ready_at,omitempty"`
	ServedAt     string `json:"served_at,omitempty"`
	DispatchedAt string `json:"dispatched_at,omitempty"`
	Runner       string `json:"runner,omitempty"`
	DeliveredAt  string `json:"delivered_at,omitempty"`

	ID            int64  `json:"id"`
	MenuItemID    int64  `json:"menu_item_id"`
	Name          string `json:"name"`
	Qty           int    `json:"qty"`
	PriceKobo     int64  `json:"price_kobo"`
	Note          string `json:"note,omitempty"`
	KitchenStatus string `json:"kitchen_status"`
	Voided        bool   `json:"voided"`
	CreatedAt     string `json:"created_at"`
}

// ---- outlets and menu ----

func (h *Hotel) SaveOutlet(ctx context.Context, o Outlet) (Outlet, error) {
	o.Name = strings.TrimSpace(o.Name)
	if o.Name == "" {
		return o, invalid("give the bar or restaurant a name")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if o.ID == 0 {
			res, err := tx.Exec(`INSERT INTO outlets (name, active, updated_at) VALUES (?, ?, ?)`, o.Name, o.Active, ts(now))
			if err != nil {
				return err
			}
			o.ID, _ = res.LastInsertId()
		} else if res, err := tx.Exec(`UPDATE outlets SET name = ?, active = ?, updated_at = ? WHERE id = ?`,
			o.Name, o.Active, ts(now), o.ID); err != nil {
			return err
		} else if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "outlets", o.ID)
	})
	return o, err
}

func (h *Hotel) ListOutlets(ctx context.Context) ([]Outlet, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, name, active FROM outlets ORDER BY active DESC, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Outlet{}
	for rows.Next() {
		var o Outlet
		if err := rows.Scan(&o.ID, &o.Name, &o.Active); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (h *Hotel) SaveMenuItem(ctx context.Context, m MenuItem) (MenuItem, error) {
	m.Name = strings.TrimSpace(m.Name)
	m.Category = strings.TrimSpace(m.Category)
	if m.Name == "" {
		return m, invalid("item name is required")
	}
	if m.PriceKobo < 0 || m.StockQty < 0 {
		return m, invalid("price and stock quantity cannot be negative")
	}
	if m.StockItemID != nil && *m.StockItemID == 0 {
		m.StockItemID = nil
	}
	if m.StockItemID != nil && m.StockQty == 0 {
		m.StockQty = 1
	}
	if m.CategoryID != nil && *m.CategoryID == 0 {
		m.CategoryID = nil
	}
	if m.Shop && m.StockItemID == nil {
		return m, invalid("a shop or minibar item must be linked to a stock item")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM outlets WHERE id = ?`, m.OutletID).Scan(&one); err != nil {
			return invalid("that bar or restaurant was not found")
		}
		now := h.now()
		if err := h.menuCategoryFor(tx, now, &m); err != nil {
			return err
		}
		if m.StockItemID != nil {
			if err := tx.QueryRow(`SELECT 1 FROM stock_items WHERE id = ?`, *m.StockItemID).Scan(&one); err != nil {
				return invalid("unknown stock item")
			}
		}
		if m.ID == 0 {
			res, err := tx.Exec(`INSERT INTO menu_items (outlet_id, name, category, category_id, price_kobo, kitchen, stock_item_id,
				stock_qty, shop, active, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.OutletID, m.Name, m.Category, nullable(m.CategoryID), m.PriceKobo, m.Kitchen, nullable(m.StockItemID), m.StockQty,
				m.Shop, m.Active, ts(now))
			if err != nil {
				return err
			}
			m.ID, _ = res.LastInsertId()
		} else if res, err := tx.Exec(`UPDATE menu_items SET outlet_id = ?, name = ?, category = ?, category_id = ?, price_kobo = ?,
			kitchen = ?, stock_item_id = ?, stock_qty = ?, shop = ?, active = ?, updated_at = ? WHERE id = ?`,
			m.OutletID, m.Name, m.Category, nullable(m.CategoryID), m.PriceKobo, m.Kitchen, nullable(m.StockItemID), m.StockQty,
			m.Shop, m.Active, ts(now), m.ID); err != nil {
			return err
		} else if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		data, e := recipe(tx, m.Recipe, m.StockItemID)
		if e != nil {
			return e
		}
		if _, e = tx.Exec("UPDATE menu_items SET recipe=? WHERE id=?", data, m.ID); e != nil {
			return e
		}
		return logChange(tx, now, "menu_items", m.ID)
	})
	return m, err
}

func nullable(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

// ListMenu lists menu items (outletID 0 = all outlets).
func (h *Hotel) ListMenu(ctx context.Context, outletID int64, activeOnly bool) ([]MenuItem, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT m.id, m.outlet_id, m.name, m.category, m.category_id, m.price_kobo, m.kitchen,
		m.stock_item_id, m.stock_qty, m.shop, m.active,m.recipe
		FROM menu_items m LEFT JOIN menu_categories c ON c.id = m.category_id
		WHERE (? = 0 OR m.outlet_id = ?) AND (? = 0 OR m.active = 1) ORDER BY COALESCE(c.sort, 0), m.category, m.name`,
		outletID, outletID, activeOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MenuItem{}
	for rows.Next() {
		var m MenuItem
		var data string
		var stock, cat sql.NullInt64
		if err := rows.Scan(&m.ID, &m.OutletID, &m.Name, &m.Category, &cat, &m.PriceKobo, &m.Kitchen, &stock, &m.StockQty,
			&m.Shop, &m.Active, &data); err != nil {
			return nil, err
		}
		if e := json.Unmarshal([]byte(data), &m.Recipe); e != nil {
			return nil, e
		}
		if stock.Valid {
			m.StockItemID = &stock.Int64
		}
		if cat.Valid {
			m.CategoryID = &cat.Int64
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---- orders ----

// OpenOrder starts a new bill at an outlet.
func (h *Hotel) OpenOrder(ctx context.Context, outletID int64, label string, by Actor) (Order, error) {
	return h.OpenTableOrder(ctx, outletID, 0, label, by)
}

// OpenTableOrder starts a new bill, for a table when tableID is set. A table
// has at most one open bill: checked here, in the same write.
func (h *Hotel) OpenTableOrder(ctx context.Context, outletID, tableID int64, label string, by Actor) (Order, error) {
	var ref string
	err := h.write(ctx, func(tx *sql.Tx) error {
		var active bool
		if err := tx.QueryRow(`SELECT active FROM outlets WHERE id = ?`, outletID).Scan(&active); err != nil || !active {
			return invalid("that bar or restaurant is closed or was removed")
		}
		var table any
		if tableID != 0 {
			name, err := freeTable(tx, outletID, tableID, "")
			if err != nil {
				return err
			}
			table = tableID
			if strings.TrimSpace(label) == "" {
				label = name
			}
		}
		var err error
		if ref, err = newCode(tx, "ORD-", "orders"); err != nil {
			return err
		}
		now := h.now()
		res, err := tx.Exec(`INSERT INTO orders (ref, outlet_id, label, status, table_id, staff_id, staff_name, created_at, updated_at)
			VALUES (?, ?, ?, 'open', ?, ?, ?, ?, ?)`, ref, outletID, strings.TrimSpace(label), table, by.ID, by.Name, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return logChange(tx, now, "orders", id)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// openOrderTx loads an order that must still be open.
func openOrderTx(tx *sql.Tx, ref string) (id, outletID int64, err error) {
	var status string
	err = tx.QueryRow(`SELECT id, outlet_id, status FROM orders WHERE ref = ?`, ref).Scan(&id, &outletID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrNotFound
	}
	if err == nil && status != "open" {
		err = &Error{"bad_state", "this order is already " + status}
		var closedAt string
		if tx.QueryRow(`SELECT closed_at FROM orders WHERE id = ?`, id).Scan(&closedAt) == nil {
			if closed, _ := orderDayClosed(tx, closedAt); closed {
				err = errOrderDayClosed
			}
		}
	}
	return
}

// recalcOrder works out an order's subtotal and total. A discount is a
// fixed amount or a rate (rounded half up), and never takes the total
// below ₦0 (rule 6).
func recalcOrder(tx *sql.Tx, h *Hotel, orderID int64) error {
	now := h.now()
	var sub, fixed int64
	var bp int
	if err := tx.QueryRow(`SELECT (SELECT COALESCE(SUM(qty * price_kobo), 0) FROM order_lines WHERE order_id = o.id AND voided = 0),
		o.discount_kobo, o.discount_bp FROM orders o WHERE o.id = ?`, orderID).Scan(&sub, &fixed, &bp); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE orders SET subtotal_kobo = ?, total_kobo = ?, updated_at = ? WHERE id = ?`,
		sub, sub-discountOn(sub, fixed, bp), ts(now), orderID); err != nil {
		return err
	}
	return logChange(tx, now, "orders", orderID)
}

// AddToOrder adds an item. Kitchen items go to the kitchen screen; items
// linked to stock take it out of the store straight away.
func (h *Hotel) AddToOrder(ctx context.Context, ref string, menuItemID int64, qty int, note string, by Actor) (Order, error) {
	if qty <= 0 || qty > 500 {
		return Order{}, invalid("quantity must be between 1 and 500")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, outletID, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		var m MenuItem
		var stock sql.NullInt64
		var data string
		var dept int64
		err = tx.QueryRow(`SELECT outlet_id, name, price_kobo, kitchen, stock_item_id, stock_qty, shop, active,recipe,(SELECT department_id FROM outlets WHERE id=menu_items.outlet_id) FROM menu_items WHERE id = ?`,
			menuItemID).Scan(&m.OutletID, &m.Name, &m.PriceKobo, &m.Kitchen, &stock, &m.StockQty, &m.Shop, &m.Active, &data, &dept)
		if err != nil || !m.Active || m.OutletID != outletID {
			return invalid("that item is not on this menu")
		}
		if e := json.Unmarshal([]byte(data), &m.Recipe); e != nil {
			return e
		}
		if stock.Valid {
			m.Recipe = append(m.Recipe, Ingredient{stock.Int64, round3(m.StockQty)})
		}
		snapshot, e := json.Marshal(m.Recipe)
		if e != nil {
			return e
		}
		kitchen := "none"
		if m.Kitchen {
			kitchen = "new"
		}
		now := h.now()
		note = strings.TrimSpace(note)
		// Tapping the same item again adds to its line, unless the kitchen
		// has already started on it.
		var lineID int64
		err = tx.QueryRow(`SELECT id FROM order_lines WHERE order_id = ? AND menu_item_id = ? AND note = ? AND voided = 0
			AND price_kobo = ? AND department_id=? AND ingredients=? AND kitchen_status IN ('none','new') ORDER BY id DESC LIMIT 1`,
			orderID, menuItemID, note, m.PriceKobo, dept, string(snapshot)).Scan(&lineID)
		switch {
		case err == nil:
			if _, err := tx.Exec(`UPDATE order_lines SET qty = qty + ?, updated_at = ? WHERE id = ?`, qty, ts(now), lineID); err != nil {
				return err
			}
		case errors.Is(err, sql.ErrNoRows):
			res, err := tx.Exec(`INSERT INTO order_lines (order_id, menu_item_id, name, qty, price_kobo, note, kitchen_status, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, orderID, menuItemID, m.Name, qty, m.PriceKobo, note, kitchen, ts(now), ts(now))
			if err != nil {
				return err
			}
			lineID, _ = res.LastInsertId()
			if _, e := tx.Exec("UPDATE order_lines SET ingredients=?, department_id=? WHERE id=?", string(snapshot), dept, lineID); e != nil {
				return e
			}
		default:
			return err
		}
		if err := logChange(tx, now, "order_lines", lineID); err != nil {
			return err
		}
		for _, part := range m.Recipe {
			if m.Shop {
				if err := shopStockLeft(tx, dept, part.Item, float64(qty)*part.Qty, m.Name); err != nil {
					return err
				}
			}
			if err := h.departmentMove(tx, now, dept, part.Item, -float64(qty)*part.Qty, "sale", m.Name, ref, by); err != nil {
				return err
			}
		}
		return recalcOrder(tx, h, orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// voidLineTx voids one line and puts its stock back.
func voidLineTx(tx *sql.Tx, h *Hotel, ref string, orderID, lineID int64, by Actor) error {
	var menuID int64
	var qty int
	var data, name string
	var dept int64
	var voided bool
	err := tx.QueryRow(`SELECT menu_item_id, qty, voided,ingredients,department_id,name FROM order_lines WHERE id = ? AND order_id = ?`, lineID, orderID).
		Scan(&menuID, &qty, &voided, &data, &dept, &name)
	if err != nil {
		return ErrNotFound
	}
	if voided {
		return nil
	}
	now := h.now()
	if _, err := tx.Exec(`UPDATE order_lines SET voided = 1, kitchen_status = CASE WHEN kitchen_status = 'none' THEN 'none' ELSE 'served' END,
		updated_at = ? WHERE id = ?`, ts(now), lineID); err != nil {
		return err
	}
	if err := logChange(tx, now, "order_lines", lineID); err != nil {
		return err
	}
	if data != "" {
		var parts []Ingredient
		if err := json.Unmarshal([]byte(data), &parts); err != nil {
			return err
		}
		for _, p := range parts {
			if err := h.departmentMove(tx, now, dept, p.Item, float64(qty)*p.Qty, "sale_void", name, ref, by); err != nil {
				return err
			}
		}
		return nil
	}
	// Before department accounting, the main store supplied all sales.
	var stock sql.NullInt64
	var stockQty float64
	if err := tx.QueryRow(`SELECT stock_item_id, stock_qty, name FROM menu_items WHERE id = ?`, menuID).Scan(&stock, &stockQty, &name); err != nil {
		return err
	}
	if stock.Valid {
		return h.departmentMove(tx, now, 1, stock.Int64, float64(qty)*stockQty, "sale_void", name, ref, by)
	}
	return nil
}

// VoidOrderLine removes a line from an open order.
func (h *Hotel) VoidOrderLine(ctx context.Context, ref string, lineID int64, by Actor) (Order, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		if err := voidLineTx(tx, h, ref, orderID, lineID, by); err != nil {
			return err
		}
		return recalcOrder(tx, h, orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// VoidOrder cancels a whole open order and returns its stock.
func (h *Hotel) VoidOrder(ctx context.Context, ref string, by Actor) (Order, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id FROM order_lines WHERE order_id = ? AND voided = 0`, orderID)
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
			if err := voidLineTx(tx, h, ref, orderID, id, by); err != nil {
				return err
			}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE orders SET status = 'void', total_kobo = 0, closed_at = ?, updated_at = ? WHERE id = ?`,
			ts(now), ts(now), orderID); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// PayOrder closes an order paid on the spot.
func (h *Hotel) PayOrder(ctx context.Context, ref, method string, by Actor) (Order, error) {
	if method == "paystack" || !validMethod(method) {
		return Order{}, invalid("payment method must be cash, pos, transfer or other")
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
		now := h.now()
		if err := h.dayOpen(tx, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE orders SET status = 'paid', method = ?, held = 0, closed_at = ?, updated_at = ? WHERE id = ?`,
			method, ts(now), ts(now), orderID); err != nil {
			return err
		}
		if err := h.orderPayment(tx, now, orderID, method, total, by); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

// ChargeOrderToRoom puts the order on an in-house guest's bill.
func (h *Hotel) ChargeOrderToRoom(ctx context.Context, ref, bookingRef string, by Actor) (Order, error) {
	return h.ChargeForService(ctx, ref, bookingRef, by, false)
}

// ChargeForService uses the same room bill transaction for dine-in and delivery.
func (h *Hotel) ChargeForService(ctx context.Context, ref, bookingRef string, by Actor, delivery bool) (Order, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		orderID, _, err := openOrderTx(tx, ref)
		if err != nil {
			return err
		}
		bookingID, err := inHouseBooking(tx, bookingRef)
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
		if delivery {
			var count int
			if err := tx.QueryRow("SELECT count(*) FROM order_lines WHERE order_id=? AND voided=0 AND kitchen_status IN ('new','preparing','ready')", orderID).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				return invalid("add a kitchen dish before dispatching room service")
			}
		}
		desc, err := orderDescription(tx, orderID, "")
		if err != nil {
			return err
		}
		now := h.now()
		// The reference stays the order's ORD- ref: that is how the bill knows a
		// tax already in bar prices isn't added again (decision 5).
		if err := h.insertLine(tx, now, bookingID, FolioLine{Kind: "charge", Description: desc, AmountKobo: total, Reference: ref}, by); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE orders SET status = 'charged', room_service=?, booking_id = ?, charged_kobo = total_kobo, held = 0, closed_at = ?,
			updated_at = ? WHERE id = ?`, delivery, bookingID, ts(now), ts(now), orderID); err != nil {
			return err
		}
		return logChange(tx, now, "orders", orderID)
	})
	if err != nil {
		return Order{}, err
	}
	return h.GetOrder(ctx, ref)
}

const orderSelect = `SELECT o.id, o.ref, o.outlet_id, t.name, o.label, o.status, o.total_kobo, o.method,
	COALESCE(b.ref, ''), COALESCE(r.number, ''), COALESCE(g.name, ''), o.staff_name, o.created_at, o.closed_at,
	o.subtotal_kobo, o.discount_kobo, o.discount_bp, o.discount_reason, o.discount_by, o.charged_kobo, o.table_id,
	COALESCE(rt.name, ''), o.held, o.held_label, o.room_service
	FROM orders o JOIN outlets t ON t.id = o.outlet_id
	LEFT JOIN restaurant_tables rt ON rt.id = o.table_id
	LEFT JOIN bookings b ON b.id = o.booking_id
	LEFT JOIN rooms r ON r.id = b.room_id
	LEFT JOIN guests g ON g.id = b.guest_id`

func (h *Hotel) ordersWhere(ctx context.Context, where string, args ...any) ([]Order, error) {
	rows, err := h.db.QueryContext(ctx, orderSelect+" WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	var out []Order
	idx := map[int64]int{}
	for rows.Next() {
		var o Order
		var table sql.NullInt64
		var fixed int64
		if err := rows.Scan(&o.ID, &o.Ref, &o.OutletID, &o.Outlet, &o.Label, &o.Status, &o.TotalKobo, &o.Method,
			&o.BookingRef, &o.RoomNumber, &o.GuestName, &o.StaffName, &o.CreatedAt, &o.ClosedAt,
			&o.SubtotalKobo, &fixed, &o.DiscountBP, &o.DiscountReason, &o.DiscountBy, &o.ChargedKobo, &table,
			&o.TableName, &o.Held, &o.HeldLabel, &o.RoomService); err != nil {
			rows.Close()
			return nil, err
		}
		if table.Valid {
			o.TableID = &table.Int64
		}
		o.DiscountKobo = o.SubtotalKobo - o.TotalKobo
		o.Lines = []OrderLine{}
		o.Payments = []OrderPayment{}
		idx[o.ID] = len(out)
		out = append(out, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []Order{}, nil
	}
	ids := make([]string, 0, len(out))
	for _, o := range out {
		ids = append(ids, fmt.Sprint(o.ID))
	}
	lrows, err := h.db.QueryContext(ctx, `SELECT order_id, id, menu_item_id, name, qty, price_kobo, note, kitchen_status, voided, created_at,started_at,ready_at,served_at,dispatched_at,runner,delivered_at
		FROM order_lines WHERE order_id IN (`+strings.Join(ids, ",")+`) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer lrows.Close()
	for lrows.Next() {
		var orderID int64
		var l OrderLine
		if err := lrows.Scan(&orderID, &l.ID, &l.MenuItemID, &l.Name, &l.Qty, &l.PriceKobo, &l.Note, &l.KitchenStatus, &l.Voided, &l.CreatedAt, &l.StartedAt, &l.ReadyAt, &l.ServedAt, &l.DispatchedAt, &l.Runner, &l.DeliveredAt); err != nil {
			return nil, err
		}
		o := &out[idx[orderID]]
		o.Lines = append(o.Lines, l)
	}
	if err := lrows.Err(); err != nil {
		return nil, err
	}
	prows, err := h.db.QueryContext(ctx, `SELECT order_id, id, method, amount_kobo, staff_name, created_at
		FROM order_payments WHERE order_id IN (`+strings.Join(ids, ",")+`) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var orderID int64
		var p OrderPayment
		if err := prows.Scan(&orderID, &p.ID, &p.Method, &p.AmountKobo, &p.StaffName, &p.CreatedAt); err != nil {
			return nil, err
		}
		o := &out[idx[orderID]]
		o.Payments = append(o.Payments, p)
	}
	return out, prows.Err()
}

// ordersWith loads the orders whose ids the query gives, oldest first, at
// most limit of them (0: all). The ids come first and the orders after, so a
// board never reads the years of orders behind it (T135). It reads and sorts
// only what the query finds.
func (h *Hotel) ordersWith(ctx context.Context, limit int, query string, args ...any) ([]Order, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := h.db.QueryContext(ctx, `SELECT DISTINCT order_id FROM (`+query+`) ORDER BY order_id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, fmt.Sprint(id))
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return []Order{}, err
	}
	rows.Close()
	return h.ordersWhere(ctx, `o.id IN (`+strings.Join(ids, ",")+`) ORDER BY o.id`)
}

// workingDishes are the lines a kitchen or waiter still has to do something
// about. The words are those of the index order_lines_working, which is what
// lets SQLite use it.
const workingDishes = `order_lines l INDEXED BY order_lines_working WHERE l.kitchen_status IN ('new','preparing','ready','dispatched') AND l.voided=0`

// GetOrder loads one order with its lines.
func (h *Hotel) GetOrder(ctx context.Context, ref string) (Order, error) {
	list, err := h.ordersWhere(ctx, "o.ref = ?", ref)
	if err != nil {
		return Order{}, err
	}
	if len(list) == 0 {
		return Order{}, ErrNotFound
	}
	return list[0], nil
}

// OpenOrders lists unpaid orders (outletID 0 = all outlets).
func (h *Hotel) OpenOrders(ctx context.Context, outletID int64) ([]Order, error) {
	return h.ordersWhere(ctx, "o.status = 'open' AND (? = 0 OR o.outlet_id = ?) ORDER BY o.id", outletID, outletID)
}

// ClosedOrders lists orders closed on a local date.
func (h *Hotel) ClosedOrders(ctx context.Context, date string, outletID int64) ([]Order, error) {
	from, to := h.dayBoundsUTC(date)
	return h.ordersWhere(ctx, `o.status != 'open' AND o.closed_at >= ? AND o.closed_at < ? AND (? = 0 OR o.outlet_id = ?)
		ORDER BY o.closed_at DESC LIMIT 500`, from, to, outletID, outletID)
}

// ClosedOrdersPage is a page of the orders closed on a local date, with the
// day's count and total for the line above the list (T105).
type ClosedOrdersPage struct {
	Paged[Order]
	Sold      int   `json:"sold"` // not void
	SoldTotal int64 `json:"sold_kobo"`
}

func (h *Hotel) ClosedOrdersPage(ctx context.Context, date string, outletID int64, page, size int) (out ClosedOrdersPage, err error) {
	if _, err := time.Parse(dateLayout, date); err != nil {
		return out, invalid("date must look like 2026-12-31")
	}
	from, to := h.dayBoundsUTC(date)
	ids, err := onePage(ctx, h.db, `SELECT o.id`, `FROM orders o`, `o.status != 'open' AND o.closed_at >= ? AND o.closed_at < ? AND (? = 0 OR o.outlet_id = ?)`,
		`o.closed_at DESC, o.id DESC`, []any{from, to, outletID, outletID}, page, size, func(rows *sql.Rows) (id int64, err error) { return id, rows.Scan(&id) })
	out.Paged = Paged[Order]{Items: []Order{}, Total: ids.Total, Page: ids.Page, Size: ids.Size}
	if err != nil || len(ids.Items) == 0 {
		return out, err
	}
	if out.Items, err = h.ordersWhere(ctx, `o.id IN (`+idList(ids.Items)+`) ORDER BY o.closed_at DESC, o.id DESC`); err != nil {
		return out, err
	}
	err = h.db.QueryRowContext(ctx, closedTotals, from, to, outletID, outletID).Scan(&out.Sold, &out.SoldTotal)
	return out, err
}

const closedTotals = `SELECT COUNT(*), COALESCE(SUM(total_kobo), 0) FROM orders
	WHERE status NOT IN ('open', 'void') AND closed_at >= ? AND closed_at < ? AND (? = 0 OR outlet_id = ?)`

// KitchenTickets lists orders that have dishes still to prepare or serve.
func (h *Hotel) KitchenTickets(ctx context.Context) ([]Order, error) {
	list, err := h.ordersWith(ctx, 0, `SELECT l.order_id FROM `+workingDishes+` AND l.kitchen_status<>'dispatched'`)
	if err != nil {
		return nil, err
	}
	for i := range list {
		kept := list[i].Lines[:0]
		for _, l := range list[i].Lines {
			if !l.Voided && l.KitchenStatus != "none" && l.KitchenStatus != "served" {
				kept = append(kept, l)
			}
		}
		list[i].Lines = kept
	}
	return list, nil
}
