package hotel

import (
	"context"
	"database/sql"
	"strings"
)

type RoomNote struct {
	Note      string `json:"note"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
}

func (h *Hotel) RoomNotes(ctx context.Context, room int64) ([]RoomNote, error) {
	rows, err := h.db.QueryContext(ctx, "SELECT note,author,created_at FROM room_notes WHERE room_id=? ORDER BY id DESC LIMIT 50", room)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RoomNote{}
	for rows.Next() {
		var n RoomNote
		if err := rows.Scan(&n.Note, &n.Author, &n.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, n)
	}
	return list, rows.Err()
}
func (h *Hotel) AddRoomNote(ctx context.Context, room int64, note string, by Actor) error {
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 500 {
		return invalid("enter a short note")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec("INSERT INTO room_notes(room_id,note,author,created_at) VALUES(?,?,?,?)", room, note, by.Name, ts(now))
		if err != nil {
			return err
		}
		id, _ := res.LastInsertId()
		return logChange(tx, now, "room_notes", id)
	})
}
func (h *Hotel) SetDND(ctx context.Context, room int64, on bool) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec("UPDATE rooms SET dnd=?,updated_at=? WHERE id=?", on, ts(now), room)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "rooms", room)
	})
}
func mayClean(tx *sql.Tx, room int64) error {
	var dnd bool
	if err := tx.QueryRow("SELECT dnd FROM rooms WHERE id=?", room).Scan(&dnd); err != nil {
		if err == sql.ErrNoRows {
			return ErrNotFound
		}
		return err
	}
	if dnd {
		return &Error{"do_not_disturb", "Do not disturb. Please skip this room."}
	}
	return nil
}

type Parking struct {
	ID         int64  `json:"id"`
	Plate      string `json:"plate"`
	Vehicle    string `json:"vehicle"`
	Ref        string `json:"ref"`
	Room       string `json:"room"`
	Guest      string `json:"guest"`
	In         string `json:"in"`
	Out        string `json:"out"`
	LoggedBy   string `json:"logged_by"`
	ReleasedBy string `json:"released_by"`
}

func plateKey(plate string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(plate)))
}
func (h *Hotel) Park(ctx context.Context, plate, vehicle, ref string, by Actor) error {
	plate = plateKey(plate)
	vehicle = strings.TrimSpace(vehicle)
	ref = strings.ToUpper(strings.TrimSpace(ref))
	if len(plate) < 2 || len(plate) > 20 || vehicle == "" || len(vehicle) > 100 {
		return invalid("check the registration plate and vehicle")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var parked bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM parking p LEFT JOIN parking_exits e ON e.parking_id=p.id WHERE p.plate=? AND e.id IS NULL)`, plate).Scan(&parked); err != nil {
			return err
		}
		if parked {
			return invalid("this vehicle is already parked")
		}
		res, err := tx.Exec(`INSERT INTO parking(plate,vehicle,booking_id,logged_by,created_at)
 SELECT ?,?,id,?,? FROM bookings WHERE ref=? AND status IN ('checked_in','confirmed')`, plate, vehicle, by.Name, ts(now), ref)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return invalid("choose a current booking")
		}
		id, _ := res.LastInsertId()
		return logChange(tx, now, "parking", id)
	})
}

// Record departure separately, even when the arrival day has closed.
func (h *Hotel) LeaveParking(ctx context.Context, id int64, by Actor) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`INSERT INTO parking_exits(parking_id,logged_by,created_at) SELECT id,?,? FROM parking WHERE id=? ON CONFLICT(parking_id) DO NOTHING`, by.Name, ts(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		exit, _ := res.LastInsertId()
		return logChange(tx, now, "parking_exits", exit)
	})
}
func (h *Hotel) Parking(ctx context.Context, q string) ([]Parking, error) {
	q = strings.TrimSpace(q)
	rows, err := h.db.QueryContext(ctx, `SELECT p.id,p.plate,p.vehicle,b.ref,r.number,g.name,p.created_at,p.logged_by,coalesce(e.created_at,''),coalesce(e.logged_by,'')
 FROM parking p JOIN bookings b ON b.id=p.booking_id JOIN guests g ON g.id=b.guest_id JOIN rooms r ON r.id=b.room_id LEFT JOIN parking_exits e ON e.parking_id=p.id
 WHERE (?='' AND e.id IS NULL) OR (?<>'' AND (instr(p.plate,?)>0 OR instr(lower(g.name||' '||r.number||' '||p.vehicle||' '||b.ref),lower(?))>0))
 ORDER BY p.id DESC LIMIT 100`, q, q, plateKey(q), q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Parking{}
	for rows.Next() {
		var v Parking
		if err := rows.Scan(&v.ID, &v.Plate, &v.Vehicle, &v.Ref, &v.Room, &v.Guest, &v.In, &v.LoggedBy, &v.Out, &v.ReleasedBy); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}
