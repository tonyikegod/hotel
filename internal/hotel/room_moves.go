package hotel

import (
	"context"
	"database/sql"
	"time"
)

// Moving to another room from a date (T64, T176): one booking, one bill, and
// a room for every night. See migration 0042 for how it is kept.

// StayRoom is the room a stay has from one night until the day it leaves
// that room.
type StayRoom struct {
	RoomID int64  `json:"room_id"`
	Number string `json:"room"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// roomsOf are a stay's rooms in order. One that never moves has its own room
// for all its nights; stored says whether there are rows for it.
func roomsOf(q queryer, bookingID int64) (list []StayRoom, stored bool, err error) {
	rows, err := q.Query(`SELECT m.room_id, r.number, m.from_date, m.to_date FROM booking_rooms m JOIN rooms r ON r.id = m.room_id
		WHERE m.booking_id = ? AND m.dropped = 0 ORDER BY m.from_date`, bookingID)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var s StayRoom
		if err := rows.Scan(&s.RoomID, &s.Number, &s.From, &s.To); err != nil {
			return nil, false, err
		}
		list = append(list, s)
	}
	if err := rows.Err(); err != nil || len(list) > 0 {
		return list, true, err
	}
	rows.Close()
	var s StayRoom
	err = q.QueryRow(`SELECT b.room_id, r.number, b.check_in, b.check_out FROM bookings b JOIN rooms r ON r.id = b.room_id WHERE b.id = ?`, bookingID).
		Scan(&s.RoomID, &s.Number, &s.From, &s.To)
	return []StayRoom{s}, false, err
}

// asLived puts the nights already slept in the room the guest really is in:
// a planned move that hasn't happened yet can't have used the new room.
func asLived(list []StayRoom, roomNow int64, today string) []StayRoom {
	at := -1
	for i, s := range list {
		if s.RoomID == roomNow && (s.From <= today || i == 0) {
			at = i
		}
	}
	if at < 0 {
		return list
	}
	out := append([]StayRoom{}, list[:at+1]...)
	for _, s := range list[at+1:] {
		s.From = maxDate(s.From, minDate(today, s.To))
		if s.From < s.To {
			out[len(out)-1].To = maxDate(out[len(out)-1].To, s.From)
			out = append(out, s)
		} else {
			out[len(out)-1].To = s.To
		}
	}
	return out
}

// fitRooms makes the rooms cover exactly in to out: the first and last ones
// stretch, those outside fall away.
func fitRooms(list []StayRoom, in, out string) []StayRoom {
	var fit []StayRoom
	for i, s := range list {
		if i == 0 {
			s.From = in
		}
		if i == len(list)-1 {
			s.To = out
		}
		s.From, s.To = maxDate(s.From, in), minDate(s.To, out)
		if s.From < s.To {
			fit = append(fit, s)
		}
	}
	if len(fit) == 0 { // no night in common with the old stay
		s := list[0]
		s.From, s.To = in, out
		return []StayRoom{s}
	}
	fit[0].From, fit[len(fit)-1].To = in, out
	return joinRooms(fit)
}

// moveFrom gives the nights from a date on to another room.
func moveFrom(list []StayRoom, to StayRoom) []StayRoom {
	var out []StayRoom
	for _, s := range list {
		if s.To = minDate(s.To, to.From); s.From < s.To {
			out = append(out, s)
		}
	}
	return joinRooms(append(out, to))
}

// joinRooms makes one of neighbours that are the same room.
func joinRooms(list []StayRoom) []StayRoom {
	out := list[:1:1]
	for _, s := range list[1:] {
		if last := &out[len(out)-1]; last.RoomID == s.RoomID {
			last.To = s.To
		} else {
			out = append(out, s)
		}
	}
	return out
}

func sameStayRooms(a, b []StayRoom) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// roomsFree checks that a stay's rooms are free for its nights from a date
// on (rule 3), in the same transaction that takes them.
func roomsFree(tx *sql.Tx, list []StayRoom, from, now string, bookingID int64) error {
	for _, s := range list {
		if f := maxDate(s.From, from); f < s.To {
			free, err := roomIsFree(tx, s.RoomID, f, s.To, now, bookingID)
			if err != nil {
				return err
			}
			if !free {
				return &Error{"conflict", "room " + s.Number + " is already booked for some of those nights"}
			}
		}
	}
	return nil
}

// keepRooms saves a stay's rooms. A stay in one room, the one it is in,
// needs no rows.
func keepRooms(tx *sql.Tx, now time.Time, bookingID, roomNow int64, list []StayRoom, stored bool) error {
	if stored {
		rows, err := tx.Query(`SELECT id FROM booking_rooms WHERE booking_id = ? AND dropped = 0`, bookingID)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE booking_rooms SET dropped = 1, updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "booking_rooms", id); err != nil {
				return err
			}
		}
	}
	if len(list) == 1 && list[0].RoomID == roomNow {
		return nil
	}
	for _, s := range list {
		res, err := tx.Exec(`INSERT INTO booking_rooms (booking_id, room_id, from_date, to_date, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			bookingID, s.RoomID, s.From, s.To, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		if err := logChange(tx, now, "booking_rooms", id); err != nil {
			return err
		}
	}
	return nil
}

// roomOn is the room a stay has on a night, or its last one.
func roomOn(list []StayRoom, day string) StayRoom {
	at := list[0]
	for _, s := range list {
		if s.From <= day {
			at = s
		}
	}
	return at
}

// plannedMove is a guest in the hotel who is due in another room.
type plannedMove struct{ ref, guest, on, number string }

// movesDue are the moves planned for today or before that haven't happened,
// by the room the guest is in and by the room they go to.
func (h *Hotel) movesDue(ctx context.Context, today string) (from, to map[int64]plannedMove, err error) {
	rows, err := h.db.QueryContext(ctx, `SELECT b.ref, g.name, b.room_id, m.room_id, r.number, m.from_date
		FROM booking_rooms m JOIN bookings b ON b.id = m.booking_id JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = m.room_id
		WHERE m.dropped = 0 AND b.status = 'checked_in' AND m.room_id <> b.room_id AND m.from_date <= ? AND m.to_date > ?`, today, today)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	from, to = map[int64]plannedMove{}, map[int64]plannedMove{}
	for rows.Next() {
		var m plannedMove
		var a, b int64
		if err := rows.Scan(&m.ref, &m.guest, &a, &b, &m.number, &m.on); err != nil {
			return nil, nil, err
		}
		from[a], to[b] = m, m
	}
	return from, to, rows.Err()
}
