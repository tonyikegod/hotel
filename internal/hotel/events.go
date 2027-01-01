package hotel

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

// Events are things that happen at the hotel that the owner may want to
// hear about: a check-in, low stock, power switched on in an empty room...
// The hotel PC never calls Telegram, SMS or email itself (rule 1). It
// records an event in the same transaction as what caused it, the event
// reaches the VPS with the rest of the change log, and the VPS sends the
// alert. Events are append-only.

// Event kinds.
const (
	EventCheckIn = "check_in"
)

// Event is one row of the events table.
type Event struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Subject   string `json:"subject"`
	Details   string `json:"details"`
	CreatedAt string `json:"created_at"`
}

// event records an event inside a write transaction (rule 4: logChange in
// the same transaction). It must be called from within h.write.
func (h *Hotel) event(tx *sql.Tx, now time.Time, kind, subject, details string) error {
	if len(details) > 1000 {
		details = details[:1000]
	}
	res, err := tx.Exec(`INSERT INTO events (kind, subject, details, created_at) VALUES (?, ?, ?, ?)`,
		kind, subject, details, ts(now))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	if err := logChange(tx, now, "events", id); err != nil {
		return err
	}
	h.eventPending = true
	return h.noteFromEvent(tx, now, kind, subject, details) // T27: staff notifications
}

// RecordEvent records an event on its own, for things that are not already
// part of a write (for example a background check).
func (h *Hotel) RecordEvent(ctx context.Context, kind, subject, details string) error {
	return h.write(ctx, func(tx *sql.Tx) error { return h.event(tx, h.now(), kind, subject, details) })
}

// EventsAfter returns up to limit events with id > after, oldest first.
func (h *Hotel) EventsAfter(ctx context.Context, after int64, limit int) ([]Event, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, kind, subject, details, created_at FROM events
		WHERE id > ? ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Kind, &e.Subject, &e.Details, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// checkInEvent records a check-in: the booking, the guest and the room.
func (h *Hotel) checkInEvent(tx *sql.Tx, now time.Time, bookingID int64, ref string) error {
	var guest, room, out string
	if err := tx.QueryRow(`SELECT g.name, r.number, b.check_out FROM bookings b JOIN guests g ON g.id = b.guest_id
		JOIN rooms r ON r.id = b.room_id WHERE b.id = ?`, bookingID).Scan(&guest, &room, &out); err != nil {
		return err
	}
	return h.event(tx, now, EventCheckIn, ref, "Room "+room+": "+guest+", until "+out)
}

// More event kinds (T29). Each is recorded in the same transaction as what
// caused it.
const (
	EventCheckOut          = "check_out"
	EventLateCheckout      = "late_checkout"
	EventOverstay          = "overstay"
	EventDeskBooking       = "desk_booking"
	EventPayment           = "payment"
	EventLowStock          = "low_stock"
	EventOutOfOrder        = "out_of_order"
	EventStaffLogin        = "staff_login"
	EventPowerTamper       = "power_tamper"
	EventPowerOverride     = "power_override"
	EventDeviceUnreachable = "device_unreachable"
)

// bookingEvent records an event about a booking, with its guest and room.
func (h *Hotel) bookingEvent(tx *sql.Tx, now time.Time, kind string, bookingID int64, ref, extra string) error {
	var guest, room, in, out string
	var total int64
	if err := tx.QueryRow(`SELECT g.name, r.number, b.check_in, b.check_out, b.total_kobo FROM bookings b
		JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id WHERE b.id = ?`, bookingID).
		Scan(&guest, &room, &in, &out, &total); err != nil {
		return err
	}
	details := "Room " + room + ": " + guest
	switch kind {
	case EventDeskBooking:
		details += ", " + in + " to " + out + ", " + nairaText(total)
	}
	if extra != "" {
		details += ". " + extra
	}
	return h.event(tx, now, kind, ref, details)
}

// overstayEvent lists the guests still in after their check-out date, when
// a day is closed.
func (h *Hotel) overstayEvent(tx *sql.Tx, now time.Time, c DayClose) error {
	if len(c.Overstays) == 0 {
		return nil
	}
	var parts []string
	for _, o := range c.Overstays {
		parts = append(parts, "Room "+o.Room+": "+o.Guest+" (due out "+o.CheckOut+")")
	}
	return h.event(tx, now, EventOverstay, c.Date, strings.Join(parts, "; "))
}

func trimNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func roomLabel(number string) string {
	if number == "" {
		return ""
	}
	return "Room " + number + ": "
}
