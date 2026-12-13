package hotel

import (
	"context"
	"database/sql"
	"time"
)

// A separate entry point keeps the kitchen permission from authorising deliveries.
func (h *Hotel) SetKitchenStatus(ctx context.Context, id int64, status string) error {
	return h.dish(ctx, id, status, Actor{}, false)
}
func (h *Hotel) RunDish(ctx context.Context, id int64, status string, by Actor) error {
	return h.dish(ctx, id, status, by, true)
}
func (h *Hotel) dish(ctx context.Context, id int64, status string, by Actor, run bool) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		var cur, ref, sent, name string
		var room bool
		if err := tx.QueryRow(`SELECT l.kitchen_status,o.ref,l.created_at,l.name,o.room_service FROM order_lines l JOIN orders o ON o.id=l.order_id WHERE l.id=? AND l.voided=0 AND o.status<>'void'`, id).Scan(&cur, &ref, &sent, &name, &room); err != nil {
			return ErrNotFound
		}
		now := h.now()
		if err := h.dayOpen(tx, now); err != nil {
			return err
		}
		if closed, err := orderDayClosed(tx, sent); err != nil {
			return err
		} else if closed {
			return errOrderDayClosed
		}
		stamp := ts(now)
		bad := &Error{"bad_state", "This dish has changed. Refresh the board."}
		if status == cur && cur != "none" {
			return nil
		}
		fields := ""
		args := []any{}
		switch {
		case run && room && status == "dispatched" && cur == "ready" && by.Name != "":
			fields = "dispatched_at=?,runner=?,"
			args = []any{stamp, by.Name}
		case run && room && status == "delivered" && cur == "dispatched":
			fields = "delivered_at=?,served_at=?,"
			args = []any{stamp, stamp}
		case run:
			return bad
		case cur == "new" && status == "preparing":
			fields = "started_at=?,"
			args = []any{stamp}
		case (cur == "preparing" || cur == "new") && status == "ready":
			fields = "ready_at=?,"
			args = []any{stamp}
		case cur == "ready" && status == "served" && !room:
			fields = "served_at=?,"
			args = []any{stamp}
		case cur == "served" && status == "undo" && !room:
			fields = "served_at='',"
			status = "ready"
		case cur == "ready" && status == "recall":
			fields = "ready_at='',started_at=COALESCE(NULLIF(started_at,''),?),"
			args = []any{stamp}
			status = "preparing"
		default:
			return bad
		}
		args = append(args, status, stamp, id)
		if _, err := tx.Exec("UPDATE order_lines SET "+fields+"kitchen_status=?,updated_at=? WHERE id=?", args...); err != nil {
			return err
		}
		if err := logChange(tx, now, "order_lines", id); err != nil {
			return err
		}
		switch status {
		case "ready":
			return h.notifyDishReady(tx, now, id)
		case "delivered":
			return h.notify(tx, now, NoteDelivered, "Delivered: "+name, ref+" · "+by.Name, "#/kitchen", "")
		}
		return nil
	})
}

func (h *Hotel) ServiceBoard(ctx context.Context, staffID int64) ([]Order, error) {
	return h.ordersWhere(ctx, `(o.status='open' AND o.staff_id=?) OR (o.status<>'void' AND EXISTS (SELECT 1 FROM order_lines l WHERE l.order_id=o.id AND l.voided=0 AND l.kitchen_status IN ('ready','dispatched'))) ORDER BY o.id LIMIT 150`, staffID)
}
func (h *Hotel) RecentServed(ctx context.Context) ([]Order, error) {
	return h.ordersWhere(ctx, `o.id IN (SELECT order_id FROM order_lines WHERE voided=0 AND kitchen_status='served' AND served_at>=?) ORDER BY o.id DESC LIMIT 50`, ts(h.now().Add(-12*time.Hour)))
}

type KitchenStat struct {
	Item    string `json:"item"`
	Hour    string `json:"hour"`
	Count   int    `json:"count"`
	Seconds int    `json:"seconds"`
}

// KitchenReport groups completed preparations by Lagos hour and dish. Times
// start when the ticket was sent, including time spent waiting to start.
func (h *Hotel) KitchenReport(ctx context.Context, date string) ([]KitchenStat, error) {
	day, err := time.ParseInLocation(dateLayout, date, h.Location)
	if err != nil {
		return nil, invalid("choose a date")
	}
	rows, err := h.db.QueryContext(ctx, `SELECT name,strftime('%H:00',created_at,'+1 hour'),SUM(qty),
CAST(ROUND(SUM((unixepoch(ready_at)-unixepoch(created_at))*qty)*1.0/SUM(qty)) AS INTEGER)
FROM order_lines WHERE kitchen_status<>'none' AND voided=0 AND ready_at<>'' AND created_at>=? AND created_at<? GROUP BY 2,1 ORDER BY 2,1`, ts(day), ts(day.AddDate(0, 0, 1)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KitchenStat{}
	for rows.Next() {
		var v KitchenStat
		if err := rows.Scan(&v.Item, &v.Hour, &v.Count, &v.Seconds); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
