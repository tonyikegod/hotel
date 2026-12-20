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
	Visitor    string `json:"visitor"` // a visitor's car: no booking
	In         string `json:"in"`
	Out        string `json:"out"`
	LoggedBy   string `json:"logged_by"`
	ReleasedBy string `json:"released_by"`
}

func plateKey(plate string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(plate)))
}

// Park logs a car arriving: a guest's (by booking code) or a visitor's (by
// the visitor's name, with no booking).
func (h *Hotel) Park(ctx context.Context, plate, vehicle, ref, visitor string, by Actor) error {
	plate = plateKey(plate)
	vehicle = strings.TrimSpace(vehicle)
	ref = strings.ToUpper(strings.TrimSpace(ref))
	visitor = strings.TrimSpace(visitor)
	if len(plate) < 2 || len(plate) > 20 || vehicle == "" || len(vehicle) > 100 {
		return invalid("check the registration plate and vehicle")
	}
	if ref == "" && (len(visitor) < 2 || len(visitor) > 80) {
		return invalid("enter the guest's booking code, or the visitor's name")
	}
	if ref != "" {
		visitor = ""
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
		var res sql.Result
		var err error
		if ref == "" {
			res, err = tx.Exec(`INSERT INTO parking(plate,vehicle,visitor,logged_by,created_at) VALUES(?,?,?,?,?)`, plate, vehicle, visitor, by.Name, ts(now))
		} else {
			res, err = tx.Exec(`INSERT INTO parking(plate,vehicle,booking_id,logged_by,created_at)
 SELECT ?,?,id,?,? FROM bookings WHERE ref=? AND status IN ('checked_in','confirmed')`, plate, vehicle, by.Name, ts(now), ref)
		}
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

const (
	parkingCols  = `SELECT p.id,p.plate,p.vehicle,coalesce(b.ref,''),coalesce(r.number,''),coalesce(g.name,''),p.visitor,p.created_at,p.logged_by,coalesce(e.created_at,''),coalesce(e.logged_by,'')`
	parkingFrom  = `FROM parking p LEFT JOIN bookings b ON b.id=p.booking_id LEFT JOIN guests g ON g.id=b.guest_id LEFT JOIN rooms r ON r.id=b.room_id LEFT JOIN parking_exits e ON e.parking_id=p.id`
	parkingWhere = `((?='' AND e.id IS NULL) OR (?<>'' AND (instr(p.plate,?)>0 OR instr(lower(coalesce(g.name,'')||' '||coalesce(r.number,'')||' '||p.vehicle||' '||coalesce(b.ref,'')||' '||p.visitor),lower(?))>0)))`
)

func scanParking(rows *sql.Rows) (v Parking, err error) {
	err = rows.Scan(&v.ID, &v.Plate, &v.Vehicle, &v.Ref, &v.Room, &v.Guest, &v.Visitor, &v.In, &v.LoggedBy, &v.Out, &v.ReleasedBy)
	return v, err
}

// Parking lists the newest cars here now, or with q the cars, past ones
// included, whose plate, guest, room or visitor match.
func (h *Hotel) Parking(ctx context.Context, q string) ([]Parking, error) {
	p, err := h.ParkingPage(ctx, q, false, 1, MaxPageSize)
	return p.Items, err
}

// ParkingPage is that list a page at a time (T105); with all and no q, every
// car ever logged.
func (h *Hotel) ParkingPage(ctx context.Context, q string, all bool, page, size int) (Paged[Parking], error) {
	q = strings.TrimSpace(q)
	where, args := parkingWhere, []any{q, q, plateKey(q), q}
	if all && q == "" {
		where, args = `1=1`, nil
	}
	return onePage(ctx, h.db, parkingCols, parkingFrom, where, `p.id DESC`, args, page, size, scanParking)
}
