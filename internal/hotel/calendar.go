package hotel

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

// CalendarStay is one booking drawn as a bar on the booking calendar.
type CalendarStay struct {
	Ref      string `json:"ref"`
	RoomID   int64  `json:"room_id"`
	Guest    string `json:"guest"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	Status   string `json:"status"`
	Source   string `json:"source"`
}

// Calendar is the rooms × dates grid the front desk plans with.
type Calendar struct {
	From  string         `json:"from"`
	To    string         `json:"to"` // exclusive
	Days  int            `json:"days"`
	Rooms []Room         `json:"rooms"`
	Stays []CalendarStay `json:"stays"`
	Today string         `json:"today"`
}

// MaxCalendarDays keeps one request small (rule 13).
const MaxCalendarDays = 62

// Calendar returns every active room and the stays that touch the days
// [from, from+days): confirmed, in-house, departed and unexpired online
// holds. Cancelled and no-show bookings take no room, so they are left out.
// Three queries, whatever the number of rooms or days.
func (h *Hotel) Calendar(ctx context.Context, from string, days int) (Calendar, error) {
	start, err := time.Parse(dateLayout, from)
	if err != nil {
		return Calendar{}, invalid("the start date must look like 2026-01-31")
	}
	if days < 1 || days > MaxCalendarDays {
		return Calendar{}, invalid("show between 1 and %d days", MaxCalendarDays)
	}
	to := start.AddDate(0, 0, days).Format(dateLayout)
	cal := Calendar{From: from, To: to, Days: days, Rooms: []Room{}, Stays: []CalendarStay{}, Today: h.Today()}

	rooms, err := h.ListRooms(ctx)
	if err != nil {
		return cal, err
	}
	for _, r := range rooms {
		if r.Active {
			cal.Rooms = append(cal.Rooms, r)
		}
	}
	// Rooms in natural number order (9 before 10), as staff walk the floors.
	sortRooms(cal.Rooms)

	// Two plain reads, put in order here: as one query with a UNION and an
	// ORDER BY, SQLite copied every row through a temporary table twice.
	if err := calendarStays(ctx, h.db, &cal.Stays, `SELECT b.ref, b.room_id, g.name, b.check_in, b.check_out, b.status, b.source
		FROM stay_rooms b JOIN guests g ON g.id = b.guest_id
		WHERE +b.check_in < ? AND b.check_out > ?
		  AND (b.status IN ('confirmed', 'checked_in', 'checked_out') OR (b.status = 'hold' AND b.hold_expires_at > ?))
		LIMIT 5000`, to, from, ts(h.now())); err != nil {
		return cal, err
	}
	if err := calendarStays(ctx, h.db, &cal.Stays, `SELECT 'BLOCK-'||id, room_id, 'Booked on '||channel, check_in, check_out, 'blocked', 'calendar'
		FROM room_blocks WHERE check_in < ? AND check_out > ? LIMIT 5000`, to, from); err != nil {
		return cal, err
	}
	sort.SliceStable(cal.Stays, func(i, j int) bool {
		a, b := cal.Stays[i], cal.Stays[j]
		if a.RoomID != b.RoomID {
			return a.RoomID < b.RoomID
		}
		return a.CheckIn < b.CheckIn
	})
	return cal, nil
}

func calendarStays(ctx context.Context, db *sql.DB, list *[]CalendarStay, query string, args ...any) error {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s CalendarStay
		if err := rows.Scan(&s.Ref, &s.RoomID, &s.Guest, &s.CheckIn, &s.CheckOut, &s.Status, &s.Source); err != nil {
			return err
		}
		*list = append(*list, s)
	}
	return rows.Err()
}

func sortRooms(rooms []Room) {
	less := func(a, b Room) bool { return naturalLess(a.Number, b.Number) }
	// Insertion sort: a hotel has at most a few hundred rooms.
	for i := 1; i < len(rooms); i++ {
		for j := i; j > 0 && less(rooms[j], rooms[j-1]); j-- {
			rooms[j], rooms[j-1] = rooms[j-1], rooms[j]
		}
	}
}
