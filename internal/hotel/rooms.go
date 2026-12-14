package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// RoomType is a sellable category (Standard, Deluxe...).
type RoomType struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Capacity    int    `json:"capacity"`
	RateKobo    int64  `json:"rate_kobo"`
	// WeekendRateKobo applies to Friday and Saturday nights (0 = same as RateKobo).
	WeekendRateKobo int64 `json:"weekend_rate_kobo"`
	SellOnline      bool  `json:"sell_online"`
	// Bed and Features are shown to guests on the booking page (T63):
	// codes from BedTypes and RoomFeatures.
	Bed      string   `json:"bed"`
	Features []string `json:"features"`
}

// Room is a physical room.
type Room struct {
	DND        bool   `json:"dnd"`
	ID         int64  `json:"id"`
	Number     string `json:"number"`
	RoomTypeID int64  `json:"room_type_id"`
	TypeName   string `json:"type_name,omitempty"`
	Active     bool   `json:"active"`
	HKStatus   string `json:"hk_status"`
	HKNote     string `json:"hk_note"`
	// Occupied: another guest is still checked in (only filled by FreeRooms).
	Occupied bool `json:"occupied,omitempty"`
}

// SaveRoomType creates (ID 0) or updates a room type.
func (h *Hotel) SaveRoomType(ctx context.Context, rt RoomType) (RoomType, error) {
	rt.Name = strings.TrimSpace(rt.Name)
	if rt.Name == "" {
		return rt, invalid("room type name is required")
	}
	if rt.RateKobo < 0 || rt.WeekendRateKobo < 0 {
		return rt, invalid("rate cannot be negative")
	}
	if rt.Capacity <= 0 {
		rt.Capacity = 2
	}
	if err := cleanRoomDetails(&rt); err != nil {
		return rt, err
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if rt.ID == 0 {
			res, err := tx.Exec(`INSERT INTO room_types (name, description, capacity, rate_kobo, weekend_rate_kobo, sell_online, bed, features, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, rt.Name, rt.Description, rt.Capacity, rt.RateKobo, rt.WeekendRateKobo, rt.SellOnline,
				rt.Bed, joinFeatures(rt.Features), ts(now))
			if err != nil {
				return err
			}
			rt.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.Exec(`UPDATE room_types SET name = ?, description = ?, capacity = ?, rate_kobo = ?,
				weekend_rate_kobo = ?, sell_online = ?, bed = ?, features = ?, updated_at = ? WHERE id = ?`,
				rt.Name, rt.Description, rt.Capacity, rt.RateKobo, rt.WeekendRateKobo, rt.SellOnline,
				rt.Bed, joinFeatures(rt.Features), ts(now), rt.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return logChange(tx, now, "room_types", rt.ID)
	})
	return rt, err
}

// ListRoomTypes lists room types, optionally only those sold online.
func (h *Hotel) ListRoomTypes(ctx context.Context, onlineOnly bool) ([]RoomType, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, name, description, capacity, rate_kobo, weekend_rate_kobo, sell_online, bed, features
		FROM room_types WHERE (? = 0 OR sell_online = 1) ORDER BY rate_kobo, id`, onlineOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoomType
	for rows.Next() {
		var rt RoomType
		var features string
		if err := rows.Scan(&rt.ID, &rt.Name, &rt.Description, &rt.Capacity, &rt.RateKobo, &rt.WeekendRateKobo, &rt.SellOnline, &rt.Bed, &features); err != nil {
			return nil, err
		}
		rt.Features = splitFeatures(features)
		out = append(out, rt)
	}
	return out, rows.Err()
}

// SaveRoom creates (ID 0) or updates a room.
func (h *Hotel) SaveRoom(ctx context.Context, r Room) (Room, error) {
	r.Number = strings.TrimSpace(r.Number)
	if r.Number == "" {
		return r, invalid("room number is required")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM room_types WHERE id = ?`, r.RoomTypeID).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return invalid("unknown room type")
			}
			return err
		}
		var taken int64
		err := tx.QueryRow(`SELECT id FROM rooms WHERE number = ? AND id != ?`, r.Number, r.ID).Scan(&taken)
		if err == nil {
			return invalid("room %s already exists", r.Number)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := h.now()
		if r.ID == 0 {
			res, err := tx.Exec(`INSERT INTO rooms (number, room_type_id, active, updated_at) VALUES (?, ?, ?, ?)`,
				r.Number, r.RoomTypeID, r.Active, ts(now))
			if err != nil {
				return err
			}
			r.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.Exec(`UPDATE rooms SET number = ?, room_type_id = ?, active = ?, updated_at = ? WHERE id = ?`,
				r.Number, r.RoomTypeID, r.Active, ts(now), r.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return logChange(tx, now, "rooms", r.ID)
	})
	return r, err
}

// ListRooms lists all rooms with their type name.
func (h *Hotel) ListRooms(ctx context.Context) ([]Room, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT r.id, r.number, r.room_type_id, t.name, r.active, r.hk_status, r.hk_note,r.dnd
		FROM rooms r JOIN room_types t ON t.id = r.room_type_id ORDER BY r.number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Room
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Number, &r.RoomTypeID, &r.TypeName, &r.Active, &r.HKStatus, &r.HKNote, &r.DND); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
