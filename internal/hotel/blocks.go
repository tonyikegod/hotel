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

// Clash is a travel-site reservation that landed on dates a guest already
// has: the room has probably been sold twice.
type Clash struct {
	Channel  string `json:"channel"`
	Room     string `json:"room"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Booking  string `json:"booking"`
	Guest    string `json:"guest"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
}

// SyncBlocks replaces a single complete feed atomically. A failed fetch must
// never be passed here as an empty calendar.
//
// A new or changed block that overlaps one of our own bookings is still
// saved (the travel site has sold the dates), but the desk is told at once
// and the clash is returned so the VPS can alert the owner.
func (h *Hotel) SyncBlocks(ctx context.Context, f FeedBlocks) ([]Clash, error) {
	if f.FeedID <= 0 || f.RoomID <= 0 || !ValidChannel(f.Channel) || len(f.Events) > 2000 {
		return nil, invalid("invalid calendar")
	}
	wanted := map[string]Block{}
	for _, b := range f.Events {
		_, a := time.Parse(dateLayout, b.Start)
		_, z := time.Parse(dateLayout, b.End)
		if a != nil || z != nil || b.End <= b.Start || b.UID == "" || len(b.UID) > 128 || wanted[b.UID].UID != "" {
			return nil, invalid("invalid calendar event")
		}
		wanted[b.UID] = b
	}
	var clashes []Clash
	err := h.write(ctx, func(tx *sql.Tx) error {
		clashes = nil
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
			found, err := h.blockClashes(tx, now, f, b)
			if err != nil {
				return err
			}
			clashes = append(clashes, found...)
		}
		if len(gone)+len(wanted) == 0 {
			return nil
		}
		return h.auditTx(tx, now, Actor{Name: "system"}, "calendar_sync", f.Channel, fmt.Sprintf("Room ID %d, %d changed, %d removed", f.RoomID, len(wanted), len(gone)))
	})
	if err != nil {
		return nil, err
	}
	return clashes, nil
}

// blockClashes finds our bookings on the block's dates and tells the desk.
func (h *Hotel) blockClashes(tx *sql.Tx, now time.Time, f FeedBlocks, blk Block) ([]Clash, error) {
	cutoff, tomorrow, err := stillIn(tx, ts(now), false)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT b.ref, g.name, r.number, b.check_in, b.check_out
		FROM stay_rooms b JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id
		WHERE b.room_id = ? AND `+overlaps+` AND `+blocking+` ORDER BY b.check_in LIMIT 20`,
		f.RoomID, blk.End, cutoff, tomorrow, blk.Start, ts(now))
	if err != nil {
		return nil, err
	}
	var out []Clash
	for rows.Next() {
		c := Clash{Channel: f.Channel, Start: blk.Start, End: blk.End}
		if err := rows.Scan(&c.Booking, &c.Guest, &c.Room, &c.CheckIn, &c.CheckOut); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, c := range out {
		body := fmt.Sprintf("%s reserved room %s for %s to %s, but %s (%s) already has it for %s to %s. Call %s or move one guest.",
			c.Channel, c.Room, noteDate(c.Start), noteDate(c.End), c.Guest, c.Booking, noteDate(c.CheckIn), noteDate(c.CheckOut), c.Channel)
		once := fmt.Sprintf("double:%d:%s:%s:%s:%s", f.FeedID, blk.UID, blk.Start, blk.End, c.Booking)
		if err := h.notify(tx, now, NoteDoubleSale, "Room "+c.Room+" may be sold twice", body, "#/booking/"+c.Booking, once); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// BusyDates contains no guest information.
func (h *Hotel) BusyDates(ctx context.Context, room int64) ([]Block, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT 'stay-'||id,check_in,check_out FROM stay_rooms WHERE room_id=? AND (status IN ('confirmed','checked_in','checked_out') OR (status='hold' AND hold_expires_at>?))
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
