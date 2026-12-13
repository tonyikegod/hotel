package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Block struct{ UID, Start, End string }
type FeedBlocks struct {
	FeedID, RoomID int64
	Channel        string
	Events         []Block
}

func ValidChannel(v string) bool { return v == "Booking.com" || v == "Airbnb" || v == "Expedia" }

// SyncBlocks replaces a single complete feed atomically. A failed fetch must
// never be passed here as an empty calendar.
func (h *Hotel) SyncBlocks(ctx context.Context, f FeedBlocks) error {
	if f.FeedID <= 0 || f.RoomID <= 0 || !ValidChannel(f.Channel) || len(f.Events) > 2000 {
		return invalid("invalid calendar")
	}
	wanted := map[string]Block{}
	for _, b := range f.Events {
		_, a := time.Parse(dateLayout, b.Start)
		_, z := time.Parse(dateLayout, b.End)
		if a != nil || z != nil || b.End <= b.Start || b.UID == "" || len(b.UID) > 128 || wanted[b.UID].UID != "" {
			return invalid("invalid calendar event")
		}
		wanted[b.UID] = b
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		rows, err := tx.Query("SELECT id,uid,check_in,check_out FROM room_blocks WHERE feed_id=?", f.FeedID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var gone []int64
		for rows.Next() {
			var id int64
			var b Block
			if err := rows.Scan(&id, &b.UID, &b.Start, &b.End); err != nil {
				return err
			}
			if next, ok := wanted[b.UID]; !ok {
				gone = append(gone, id)
			} else if next == b {
				delete(wanted, b.UID)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range gone {
			if _, err := tx.Exec("DELETE FROM room_blocks WHERE id=?", id); err != nil {
				return err
			}
			if err := logDelete(tx, now, "room_blocks", id); err != nil {
				return err
			}
		}
		for _, b := range wanted {
			var id int64
			err := tx.QueryRow(`INSERT INTO room_blocks(room_id,feed_id,uid,channel,check_in,check_out,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(feed_id,uid) DO UPDATE SET check_in=excluded.check_in,check_out=excluded.check_out,updated_at=excluded.updated_at RETURNING id`, f.RoomID, f.FeedID, b.UID, f.Channel, b.Start, b.End, ts(now)).Scan(&id)
			if err != nil {
				return err
			}
			if err := logChange(tx, now, "room_blocks", id); err != nil {
				return err
			}
		}
		if len(gone)+len(wanted) == 0 {
			return nil
		}
		return h.auditTx(tx, now, Actor{Name: "system"}, "calendar_sync", f.Channel, fmt.Sprintf("Room ID %d, %d changed, %d removed", f.RoomID, len(wanted), len(gone)))
	})
}

// BusyDates contains no guest information.
func (h *Hotel) BusyDates(ctx context.Context, room int64) ([]Block, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT 'stay-'||id,check_in,check_out FROM bookings WHERE room_id=? AND (status IN ('confirmed','checked_in','checked_out') OR (status='hold' AND hold_expires_at>?))
 UNION ALL SELECT 'block-'||id,check_in,check_out FROM room_blocks WHERE room_id=? ORDER BY 2`, room, ts(h.now()), room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Block{}
	for rows.Next() {
		var b Block
		if err := rows.Scan(&b.UID, &b.Start, &b.End); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
