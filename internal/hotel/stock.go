package hotel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// StockItem is something the store holds.
type StockItem struct {
	Category     string  `json:"category"`
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Unit         string  `json:"unit"`
	OnHand       float64 `json:"on_hand"`
	ReorderLevel float64 `json:"reorder_level"`
	CostKobo     int64   `json:"cost_kobo"`
	Active       bool    `json:"active"`
	Low          bool    `json:"low"`
}

// StockMove is one change to a stock count.
type StockMove struct {
	ID          int64   `json:"id"`
	Kind        string  `json:"kind"`
	Qty         float64 `json:"qty"`
	OnHandAfter float64 `json:"on_hand_after"`
	Note        string  `json:"note"`
	Ref         string  `json:"ref"`
	StaffName   string  `json:"staff_name"`
	CreatedAt   string  `json:"created_at"`
}

func round3(f float64) float64 { return math.Round(f*1000) / 1000 }

// SaveStockItem creates (ID 0) or updates an item. The count on hand only
// changes through stock moves.
func (h *Hotel) SaveStockItem(ctx context.Context, it StockItem) (StockItem, error) {
	it.Name = strings.TrimSpace(it.Name)
	it.Unit = strings.TrimSpace(it.Unit)
	if it.Name == "" {
		return it, invalid("item name is required")
	}
	if it.Unit == "" {
		it.Unit = "pcs"
	}
	if it.ReorderLevel < 0 || it.CostKobo < 0 {
		return it, invalid("reorder level and cost cannot be negative")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if it.ID == 0 {
			res, err := tx.Exec(`INSERT INTO stock_items (name, unit, reorder_level, cost_kobo, active, updated_at)
				VALUES (?, ?, ?, ?, ?, ?)`, it.Name, it.Unit, it.ReorderLevel, it.CostKobo, it.Active, ts(now))
			if err != nil {
				if strings.Contains(err.Error(), "UNIQUE") {
					return invalid("%s already exists", it.Name)
				}
				return err
			}
			it.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.Exec(`UPDATE stock_items SET name = ?, unit = ?, reorder_level = ?, cost_kobo = ?, active = ?,
				updated_at = ? WHERE id = ?`, it.Name, it.Unit, it.ReorderLevel, it.CostKobo, it.Active, ts(now), it.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		if _, err := tx.Exec("UPDATE stock_items SET category=? WHERE id=?", strings.TrimSpace(it.Category), it.ID); err != nil {
			return err
		}
		return logChange(tx, now, "stock_items", it.ID)
	})
	return it, err
}

const stockSelect = `SELECT id, name, unit, on_hand, reorder_level, cost_kobo, active,category FROM stock_items`

func (h *Hotel) stockWhere(ctx context.Context, where string, args ...any) ([]StockItem, error) {
	rows, err := h.db.QueryContext(ctx, stockSelect+" WHERE "+where+" ORDER BY name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StockItem{}
	for rows.Next() {
		var it StockItem
		if err := rows.Scan(&it.ID, &it.Name, &it.Unit, &it.OnHand, &it.ReorderLevel, &it.CostKobo, &it.Active, &it.Category); err != nil {
			return nil, err
		}
		it.OnHand = round3(it.OnHand)
		it.Low = it.Active && it.OnHand <= it.ReorderLevel
		out = append(out, it)
	}
	return out, rows.Err()
}

// ListStock lists all stock items.
func (h *Hotel) ListStock(ctx context.Context) ([]StockItem, error) {
	return h.stockWhere(ctx, "1 = 1")
}

// LowStock lists active items at or below their reorder level.
func (h *Hotel) LowStock(ctx context.Context) ([]StockItem, error) {
	return h.stockWhere(ctx, "active = 1 AND on_hand <= reorder_level")
}

// moveStock changes a count inside an existing transaction.
func (h *Hotel) moveStock(tx *sql.Tx, now time.Time, itemID int64, delta float64, kind, note, ref string, by Actor) error {
	if err := h.dayOpen(tx, now); err != nil {
		return err
	}
	var onHand, reorder float64
	var name, unit string
	err := tx.QueryRow(`SELECT on_hand, reorder_level, name, unit FROM stock_items WHERE id = ?`, itemID).Scan(&onHand, &reorder, &name, &unit)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("unknown stock item")
	}
	if err != nil {
		return err
	}
	after := round3(onHand + delta)
	if _, err := tx.Exec(`UPDATE stock_items SET on_hand = ?, updated_at = ? WHERE id = ?`, after, ts(now), itemID); err != nil {
		return err
	}
	if err := logChange(tx, now, "stock_items", itemID); err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO stock_moves (stock_item_id, kind, qty, on_hand_after, note, ref, staff_name, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, itemID, kind, round3(delta), after, note, ref, by.Name, ts(now))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	if err := logChange(tx, now, "stock_moves", id); err != nil {
		return err
	}
	// Low stock: only when this move takes it to or below the reorder level,
	// so every sale after that does not raise the alert again.
	if reorder > 0 && onHand > reorder && after <= reorder {
		return h.event(tx, now, EventLowStock, name, fmt.Sprintf("%s %s left (reorder at %s)", trimNum(after), unit, trimNum(reorder)))
	}
	return nil
}

// MoveStock records a delivery (receive), a transfer out (issue) or a
// physical count (count: qty is what was counted).
func (h *Hotel) MoveStock(ctx context.Context, itemID int64, kind string, qty float64, note string, by Actor) (StockItem, error) {
	note = strings.TrimSpace(note)
	if qty < 0 || (kind != "count" && qty == 0) {
		return StockItem{}, invalid("quantity must be more than zero")
	}
	if kind == "issue" && note == "" {
		return StockItem{}, invalid("say where the stock is going (e.g. Bar, Kitchen, Housekeeping)")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var delta float64
		switch kind {
		case "receive":
			delta = qty
		case "issue":
			delta = -qty
		case "count":
			var onHand float64
			if err := tx.QueryRow(`SELECT on_hand FROM stock_items WHERE id = ?`, itemID).Scan(&onHand); err != nil {
				return ErrNotFound
			}
			left, err := departmentLeft(tx, 1, itemID)
			if err != nil {
				return err
			}
			delta = qty - left
		default:
			return invalid("kind must be receive, issue or count")
		}
		return h.departmentMove(tx, h.now(), 1, itemID, delta, kind, note, "", by)
	})
	if err != nil {
		return StockItem{}, err
	}
	list, err := h.stockWhere(ctx, "id = ?", itemID)
	if err != nil || len(list) == 0 {
		return StockItem{}, ErrNotFound
	}
	return list[0], nil
}

const stockMoveCols = `SELECT id, kind, qty, on_hand_after, note, ref, staff_name, created_at`

func scanStockMove(rows *sql.Rows) (m StockMove, err error) {
	err = rows.Scan(&m.ID, &m.Kind, &m.Qty, &m.OnHandAfter, &m.Note, &m.Ref, &m.StaffName, &m.CreatedAt)
	return m, err
}

// StockMoves lists an item's latest movements, newest first.
func (h *Hotel) StockMoves(ctx context.Context, itemID int64) ([]StockMove, error) {
	rows, err := h.db.QueryContext(ctx, stockMoveCols+` FROM stock_moves WHERE stock_item_id = ? ORDER BY id DESC LIMIT 200`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StockMove{}
	for rows.Next() {
		m, err := scanStockMove(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// StockMovesPage is an item's whole history, a page at a time (T105).
func (h *Hotel) StockMovesPage(ctx context.Context, itemID int64, page, size int) (Paged[StockMove], error) {
	return onePage(ctx, h.db, stockMoveCols, `FROM stock_moves`, `stock_item_id = ?`, `id DESC`, []any{itemID}, page, size, scanStockMove)
}
