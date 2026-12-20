package hotel

// Rooms that are not ready (T98, T102).
//
// No guest goes into a room housekeeping hasn't finished. The desk can:
//   - choose another room;
//   - record that the guest has arrived and is waiting (MarkArrived, or
//     DeskBooking.Arrived for a walk-in). The bell tells the desk as soon as
//     housekeeping marks the room clean (tellRoomReady);
//   - ask a manager: someone with the "approve" permission, with a reason.
//     Both go in the activity log, in the same transaction as the check-in.
//
// A room with a guest in it, or out of order, is never opened this way.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// RoomOverride is a manager's decision to let a guest into a room that
// isn't clean yet. Only ApproveRoomOverride makes one, so there is always an
// approver and a reason.
type RoomOverride struct {
	reason   string
	by       Actor  // who was at the desk
	approver string // the manager
}

// ApproveRoomOverride checks that a manager agrees: st themselves when they
// may approve, or the manager whose username and PIN came with the request.
func (h *Hotel) ApproveRoomOverride(ctx context.Context, st Staff, reason string, ap *Approval) (*RoomOverride, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) < 4 {
		return nil, invalid("say why the guest must go into this room before it is clean")
	}
	if len(reason) > 200 {
		return nil, invalid("the reason is too long")
	}
	ov := &RoomOverride{reason: reason, by: Actor{ID: st.ID, Name: st.Display()}, approver: st.Display()}
	if st.Can(PermApprove) {
		return ov, nil
	}
	if ap == nil || strings.TrimSpace(ap.Username) == "" {
		return nil, &Error{"approval_required", "Letting a guest into a room that isn't clean yet needs a supervisor's approval."}
	}
	name, err := h.supervisorPIN(ctx, ap)
	if err != nil {
		return nil, err
	}
	ov.approver = name
	return ov, nil
}

func notReady(hkStatus string) bool { return hkStatus == "dirty" || hkStatus == "cleaning" }

var notReadyWords = map[string]string{"dirty": "has not been cleaned since the last guest left", "cleaning": "is still being cleaned"}

// roomNotReady stops a guest being put into a room that isn't clean, unless
// a manager agreed (ov). Out of order is refused always. When the override
// was needed it is written to the activity log here, under ref.
func (h *Hotel) roomNotReady(tx *sql.Tx, now time.Time, roomID int64, ref string, ov *RoomOverride) error {
	var number, status string
	if err := tx.QueryRow(`SELECT number, hk_status FROM rooms WHERE id = ?`, roomID).Scan(&number, &status); err != nil {
		return err
	}
	if status == "out_of_order" {
		return &Error{"room_out_of_order", "room " + number + " is out of order. Choose another room, or put the room back in use in Repairs first"}
	}
	if !notReady(status) {
		return nil
	}
	if ov == nil {
		return &Error{"room_not_ready", "room " + number + " " + notReadyWords[status] +
			". Choose a clean room, record that the guest is waiting, or ask a manager"}
	}
	return h.auditTx(tx, now, ov.by, "room_override", ref, "Room "+number+" "+notReadyWords[status]+". Reason: "+ov.reason+
		". Approved by "+ov.approver)
}

// MarkArrived records that a guest is at the hotel, waiting for their room.
// Doing it twice keeps the first time.
func (h *Hotel) MarkArrived(ctx context.Context, ref string) (Booking, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id int64
		var status, checkIn, arrived string
		err := tx.QueryRow(`SELECT id, status, check_in, arrived_at FROM bookings WHERE ref = ?`, ref).Scan(&id, &status, &checkIn, &arrived)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "confirmed" {
			return &Error{"bad_state", "only a guest who is booked and not checked in yet can be recorded as waiting"}
		}
		if checkIn > h.Today() {
			return &Error{"too_early", "this booking starts on a later day. Change the arrival date to today first"}
		}
		if arrived != "" {
			return nil
		}
		return setArrived(tx, h.now(), id)
	})
	if err != nil {
		return Booking{}, err
	}
	return h.GetBooking(ctx, ref)
}

func setArrived(tx *sql.Tx, now time.Time, bookingID int64) error {
	if _, err := tx.Exec(`UPDATE bookings SET arrived_at = ?, updated_at = ? WHERE id = ? AND arrived_at = ''`,
		ts(now), ts(now), bookingID); err != nil {
		return err
	}
	return logChange(tx, now, "bookings", bookingID)
}

// tellRoomReady tells the desk that a room with a guest due today is clean.
// A guest already waiting comes first, and the message says since when.
func (h *Hotel) tellRoomReady(tx *sql.Tx, now time.Time, roomID int64) error {
	var ref, guest, number, arrived string
	today := now.In(h.Location).Format(dateLayout)
	err := tx.QueryRow(`SELECT b.ref, g.name, r.number, b.arrived_at FROM bookings b
		JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id
		WHERE b.room_id = ? AND b.status = 'confirmed' AND b.check_in <= ? AND b.check_out > ?
		  AND NOT EXISTS (SELECT 1 FROM bookings i WHERE i.room_id = b.room_id AND i.status = 'checked_in')
		ORDER BY b.arrived_at = '', b.check_in DESC LIMIT 1`, roomID, today, today).Scan(&ref, &guest, &number, &arrived)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	title, body := "Room "+number+" is ready for "+guest, "Expected today. The room is clean."
	if t, err := time.Parse(time.RFC3339, arrived); err == nil {
		body = "Waiting since " + clock12(t.In(h.Location)) + ". You can check them in now."
	}
	return h.notify(tx, now, NoteGuestRoom, title, body, "#/booking/"+ref, "")
}
