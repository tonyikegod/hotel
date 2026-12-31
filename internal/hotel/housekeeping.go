package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

var hkStatuses = map[string]bool{"clean": true, "dirty": true, "cleaning": true, "inspected": true, "out_of_order": true}

// SetHousekeeping updates a room's cleaning state and returns its number.
func (h *Hotel) SetHousekeeping(ctx context.Context, roomID int64, status, note string) (string, error) {
	if !hkStatuses[status] {
		return "", invalid("status must be dirty, cleaning, clean, inspected or out_of_order")
	}
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		return "", invalid("note is too long")
	}
	var number string
	err := h.write(ctx, func(tx *sql.Tx) error {
		if status != "out_of_order" && status != "dirty" {
			if err := mayClean(tx, roomID); err != nil {
				return err
			}
		}
		var was string
		if err := tx.QueryRow(`SELECT hk_status FROM rooms WHERE id = ?`, roomID).Scan(&was); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		// A maintenance room hold must be released through the fault workflow,
		// not by changing the housekeeping state.
		if status != "out_of_order" {
			var held bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM maintenance_requests
				WHERE room_id = ? AND out_of_order = 1 AND status IN ('open', 'assigned', 'in_progress'))`, roomID).Scan(&held); err != nil {
				return err
			}
			if held {
				return invalid("room is held out of order by an active maintenance request; release the maintenance hold first")
			}
		}
		res, err := tx.Exec(`UPDATE rooms SET hk_status = ?, hk_note = ?, updated_at = ? WHERE id = ?`,
			status, note, ts(h.now()), roomID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if err := tx.QueryRow(`SELECT number FROM rooms WHERE id = ?`, roomID).Scan(&number); err != nil {
			return err
		}
		if err := logChange(tx, h.now(), "rooms", roomID); err != nil {
			return err
		}
		if status != "out_of_order" {
			if (notReady(was) || was == "out_of_order") && !notReady(status) {
				return h.tellRoomReady(tx, h.now(), roomID)
			}
			return nil
		}
		return h.event(tx, h.now(), EventOutOfOrder, "Room "+number, note)
	})
	return number, err
}

// BoardBooking is the booking shown on a room tile.
type BoardBooking struct {
	Ref      string `json:"ref"`
	Guest    string `json:"guest"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	Status   string `json:"status"`
	MoveTo   string `json:"move_to,omitempty"` // the room they are due to move to today
}

// BoardRoom is one tile on the room board.
type BoardRoom struct {
	Block string `json:"block,omitempty"`
	Room
	// State: vacant | occupied | due_out | arriving | out_of_order
	State string `json:"state"`
	// GivenTo is who has the room to clean today.
	GivenTo string        `json:"given_to,omitempty"`
	Current *BoardBooking `json:"current,omitempty"`
	Arrival *BoardBooking `json:"arrival,omitempty"`
}

// RoomBoard shows every room today: who is in it, who arrives, and whether
// it is clean.
func (h *Hotel) RoomBoard(ctx context.Context) ([]BoardRoom, error) {
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		return nil, err
	}
	today := h.Today()
	rows, err := h.db.QueryContext(ctx, `SELECT b.room_id, b.ref, g.name, b.check_in, b.check_out, b.status
		FROM bookings b JOIN guests g ON g.id = b.guest_id
		WHERE (b.status = 'checked_in') OR (b.status = 'confirmed' AND b.check_in = ?)`, today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	current := map[int64]*BoardBooking{}
	arriving := map[int64]*BoardBooking{}
	for rows.Next() {
		var roomID int64
		var b BoardBooking
		if err := rows.Scan(&roomID, &b.Ref, &b.Guest, &b.CheckIn, &b.CheckOut, &b.Status); err != nil {
			return nil, err
		}
		if b.Status == "checked_in" {
			current[roomID] = &b
		} else {
			arriving[roomID] = &b
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	blocks, err := h.db.QueryContext(ctx, "SELECT room_id,channel FROM room_blocks WHERE check_in<=? AND check_out>? ORDER BY id", today, today)
	if err != nil {
		return nil, err
	}
	defer blocks.Close()
	labels := map[int64]string{}
	for blocks.Next() {
		var id int64
		var name string
		if err := blocks.Scan(&id, &name); err != nil {
			return nil, err
		}
		labels[id] = "Booked on " + name
	}
	if err := blocks.Err(); err != nil {
		return nil, err
	}
	given := map[int64]string{}
	jobs, err := h.db.QueryContext(ctx, `SELECT room_id, staff_name FROM hk_tasks WHERE date = ? AND status IN ('to_clean', 'cleaning')`, today)
	if err != nil {
		return nil, err
	}
	defer jobs.Close()
	for jobs.Next() {
		var id int64
		var name string
		if err := jobs.Scan(&id, &name); err != nil {
			return nil, err
		}
		given[id] = name
	}
	if err := jobs.Err(); err != nil {
		return nil, err
	}
	leaving, coming, err := h.movesDue(ctx, today)
	if err != nil {
		return nil, err
	}
	for id, m := range leaving {
		if current[id] != nil {
			current[id].MoveTo = m.number
		}
	}
	for id, m := range coming {
		labels[id] = m.guest + " moves in today"
	}
	out := make([]BoardRoom, 0, len(rooms))
	for _, r := range rooms {
		br := BoardRoom{Block: labels[r.ID], Room: r, GivenTo: given[r.ID], Current: current[r.ID], Arrival: arriving[r.ID], State: "vacant"}
		switch {
		case r.HKStatus == "out_of_order":
			br.State = "out_of_order"
		case br.Current != nil && br.Current.CheckOut <= today:
			br.State = "due_out"
		case br.Current != nil:
			br.State = "occupied"
		case br.Arrival != nil:
			br.State = "arriving"
		case br.Block != "":
			br.State = "blocked"
		}
		out = append(out, br)
	}
	return out, nil
}

// Today is the front-desk dashboard.
type Today struct {
	Date              string    `json:"date"`
	Rooms             int       `json:"rooms"`
	InHouse           int       `json:"in_house"`
	OccupancyPct      float64   `json:"occupancy_pct"`
	Dirty             int       `json:"dirty"`
	OutOfOrder        int       `json:"out_of_order"`
	OnlineHolds       int       `json:"online_holds"`
	PaymentsTodayKobo int64     `json:"payments_today_kobo"`
	PosSalesTodayKobo int64     `json:"pos_sales_today_kobo"`
	OpenOrders        int       `json:"open_orders"`
	LowStock          int       `json:"low_stock"`
	Arrivals          []Booking `json:"arrivals"`
	Departures        []Booking `json:"departures"`
	Arrived           []Booking `json:"arrived"` // checked in today
	LeftToday         int       `json:"left_today"`
	OpenFaults        int       `json:"open_faults"`
	UrgentFaults      int       `json:"urgent_faults"`
	// Overstays are departures past the hotel's check-out time (or date).
	Overstays    []string `json:"overstays"` // booking refs
	CheckoutTime string   `json:"checkout_time"`
	// ArrivalsTotal and DeparturesTotal count every booking due, also when
	// the lists stop at TodayListMost (T95): the screen says "500 of 612"
	// instead of hiding the rest. Old bookings never marked no-show stay
	// "arriving" until someone does.
	ArrivalsTotal   int `json:"arrivals_total"`
	DeparturesTotal int `json:"departures_total"`
}

// TodayListMost is the most bookings each of today's lists sends.
const TodayListMost = 500

// TodayView builds the dashboard for the hotel's current local date.
func (h *Hotel) TodayView(ctx context.Context) (Today, error) {
	t := Today{Date: h.Today()}
	err := h.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM rooms WHERE active = 1),
		(SELECT COUNT(*) FROM rooms WHERE active = 1 AND hk_status IN ('dirty', 'cleaning')),
		(SELECT COUNT(*) FROM rooms WHERE active = 1 AND hk_status = 'out_of_order'),
		(SELECT COUNT(*) FROM bookings WHERE status = 'checked_in'),
		(SELECT COUNT(*) FROM bookings WHERE status = 'hold' AND hold_expires_at > ?)`, ts(h.now())).
		Scan(&t.Rooms, &t.Dirty, &t.OutOfOrder, &t.InHouse, &t.OnlineHolds)
	if err != nil {
		return t, err
	}
	if t.Rooms > 0 {
		t.OccupancyPct = round1(100 * float64(t.InHouse) / float64(t.Rooms))
	}
	from, to := h.dayBoundsUTC(t.Date)
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN kind = 'payment' THEN amount_kobo
		WHEN kind = 'refund' THEN -amount_kobo END), 0) FROM folio_lines
		WHERE voided = 0 AND created_at >= ? AND created_at < ?`, from, to).Scan(&t.PaymentsTodayKobo); err != nil {
		return t, err
	}
	// Bar and restaurant: money taken on the spot counts as received today.
	var posPaid int64
	if err := h.db.QueryRowContext(ctx, `SELECT
		(SELECT COALESCE(SUM(amount_kobo), 0) FROM order_payments WHERE created_at >= ? AND created_at < ?),
		COALESCE(SUM(CASE WHEN status IN ('paid','charged') THEN total_kobo END), 0),
		(SELECT COUNT(*) FROM orders WHERE status = 'open'),
		(SELECT COUNT(*) FROM stock_items WHERE active = 1 AND on_hand <= reorder_level)
		FROM orders WHERE closed_at >= ? AND closed_at < ?`, from, to, from, to).
		Scan(&posPaid, &t.PosSalesTodayKobo, &t.OpenOrders, &t.LowStock); err != nil {
		return t, err
	}
	t.PaymentsTodayKobo += posPaid
	var company int64
	if err := h.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(kobo), 0) FROM `+companyMoney+` WHERE date = ?`, t.Date).Scan(&company); err != nil {
		return t, err
	}
	t.PaymentsTodayKobo += company
	if t.Arrivals, err = h.listWhere(ctx, `b.status = 'confirmed' AND b.check_in <= ?`, t.Date); err != nil {
		return t, err
	}
	t.Departures, err = h.listWhere(ctx, `b.status = 'checked_in' AND b.check_out <= ?`, t.Date)
	if err != nil {
		return t, err
	}
	if err := h.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM bookings WHERE status = 'confirmed' AND check_in <= ?),
		(SELECT COUNT(*) FROM bookings WHERE status = 'checked_in' AND check_out <= ?)`, t.Date, t.Date).
		Scan(&t.ArrivalsTotal, &t.DeparturesTotal); err != nil {
		return t, err
	}
	if t.Arrived, err = h.listWhere(ctx, `b.status IN ('checked_in', 'checked_out') AND b.checked_in_at >= ? AND b.checked_in_at < ?`, from, to); err != nil {
		return t, err
	}
	if err := h.db.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM bookings WHERE status = 'checked_out' AND checked_out_at >= ? AND checked_out_at < ?),
		(SELECT COUNT(*) FROM maintenance_requests WHERE status IN ('open', 'assigned', 'in_progress')),
		(SELECT COUNT(*) FROM maintenance_requests WHERE status IN ('open', 'assigned', 'in_progress') AND priority = 'urgent')`, from, to).
		Scan(&t.LeftToday, &t.OpenFaults, &t.UrgentFaults); err != nil {
		return t, err
	}
	rules, err := h.CheckoutRules(ctx)
	if err != nil {
		return t, err
	}
	t.CheckoutTime, t.Overstays = rules.CheckoutTime, []string{}
	nowHM := h.now().In(h.Location).Format("15:04")
	for _, d := range t.Departures {
		if overstaying(d, t.Date, nowHM, rules.CheckoutTime) {
			t.Overstays = append(t.Overstays, d.Ref)
		}
	}
	return t, err
}

// dayBoundsUTC turns a local date into the UTC timestamps that bound it.
func (h *Hotel) dayBoundsUTC(date string) (string, string) {
	d, _ := time.ParseInLocation(dateLayout, date, h.Location)
	return ts(d), ts(d.AddDate(0, 0, 1))
}

func (h *Hotel) listWhere(ctx context.Context, where string, args ...any) ([]Booking, error) {
	rows, err := h.db.QueryContext(ctx, bookingSelect+" WHERE "+where+" ORDER BY r.number LIMIT "+strconv.Itoa(TodayListMost), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Booking{}
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SearchBookings finds bookings by reference, guest name or phone.
func (h *Hotel) SearchBookings(ctx context.Context, q string) ([]Booking, error) {
	q = strings.TrimSpace(q)
	if len(q) < 2 {
		return []Booking{}, nil
	}
	// Treat staff input literally; SQL LIKE wildcards must not widen a search.
	like := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
	return h.listWhere(ctx, `b.ref LIKE ? ESCAPE '!' OR g.name LIKE ? ESCAPE '!' OR g.phone LIKE ? ESCAPE '!' OR bg.ref LIKE ? ESCAPE '!'`, like, like, like, like)
}

// InHouse lists checked-in guests (for "charge to room").
func (h *Hotel) InHouse(ctx context.Context) ([]Booking, error) {
	return h.listWhere(ctx, `b.status = 'checked_in'`)
}
