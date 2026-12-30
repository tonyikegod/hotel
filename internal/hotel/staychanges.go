package hotel

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// StayChangeRequest changes a stay's dates and/or room. Empty fields keep
// their current value.
type StayChangeRequest struct {
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	RoomID   int64  `json:"room_id"`
	// From is the first night in RoomID, when only the rest of the stay
	// moves: today for a guest who moves now, or a later day. Empty is the
	// whole stay, or for a guest who is in, from today.
	From string `json:"from"`
	// Pricing of the new stay:
	//   keep (default): nights that stay keep what they cost; added nights
	//     come from the price list of the (new) room type; removed nights
	//     are taken off at the stay's average nightly rate.
	//   list: the whole stay at today's price list for the room type.
	//   rate: RateKobo for every night.
	// With From, list and rate are for the nights from then on; the nights
	// before keep their share of what the stay costs now.
	Pricing  string `json:"pricing"`
	RateKobo int64  `json:"rate_kobo"`
	Reason   string `json:"reason"`
	By       Actor  `json:"-"`
	// Override moves a guest who is in into a room that isn't clean yet,
	// because a manager agreed (T102).
	Override *RoomOverride `json:"-"`
}

// StayChange is one change to a stay, as kept in the history (and as a
// preview before saving).
type StayChange struct {
	ID           int64  `json:"id,omitempty"`
	Ref          string `json:"ref"`
	OldRoomID    int64  `json:"old_room_id"`
	NewRoomID    int64  `json:"new_room_id"`
	OldRoom      string `json:"old_room"`
	NewRoom      string `json:"new_room"`
	From         string `json:"from,omitempty"` // the first night in the new room, when not the whole stay
	OldCheckIn   string `json:"old_check_in"`
	OldCheckOut  string `json:"old_check_out"`
	NewCheckIn   string `json:"new_check_in"`
	NewCheckOut  string `json:"new_check_out"`
	OldTotalKobo int64  `json:"old_total_kobo"`
	NewTotalKobo int64  `json:"new_total_kobo"`
	Pricing      string `json:"pricing"`
	Reason       string `json:"reason,omitempty"`
	StaffName    string `json:"staff_name,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
	// NotReady, in a preview only, says the new room isn't clean yet.
	NotReady string `json:"not_ready,omitempty"`
}

// Summary describes the change in a few words, for the bill and audit log.
func (c StayChange) Summary() string {
	var parts []string
	if c.OldCheckIn != c.NewCheckIn || c.OldCheckOut != c.NewCheckOut {
		parts = append(parts, c.OldCheckIn+"→"+c.OldCheckOut+" now "+c.NewCheckIn+"→"+c.NewCheckOut)
	}
	if c.OldRoomID != c.NewRoomID {
		room := "room " + c.OldRoom + " → " + c.NewRoom
		if c.From != "" {
			room += " from " + c.From
		}
		parts = append(parts, room)
	}
	if c.OldTotalKobo != c.NewTotalKobo {
		parts = append(parts, "room charge "+nairaText(c.OldTotalKobo)+" → "+nairaText(c.NewTotalKobo))
	}
	return strings.Join(parts, "; ")
}

var errPreview = errors.New("preview only")

func nightsBetween(a, b string) int {
	x, _ := time.Parse(dateLayout, a)
	y, _ := time.Parse(dateLayout, b)
	return int(y.Sub(x).Hours() / 24)
}

func maxDate(a, b string) string {
	if a > b {
		return a
	}
	return b
}

func minDate(a, b string) string {
	if a < b {
		return a
	}
	return b
}

// ChangeStay extends, shortens or moves a stay, or moves the guest to
// another room, all in one transaction: the new room must be free for the
// new nights (rule 3), the booking keeps its current values, and the change
// is kept in stay_changes. With preview it works everything out and saves
// nothing.
func (h *Hotel) ChangeStay(ctx context.Context, ref string, req StayChangeRequest, preview bool) (StayChange, error) {
	req.Reason = strings.TrimSpace(req.Reason)
	if len(req.Reason) > 200 {
		return StayChange{}, invalid("the reason is too long")
	}
	switch req.Pricing {
	case "":
		req.Pricing = "keep"
	case "keep", "list":
	case "rate":
		if req.RateKobo <= 0 {
			return StayChange{}, invalid("type the rate per night")
		}
	default:
		return StayChange{}, invalid("pricing must be keep, list or rate")
	}
	today := h.Today()
	var out StayChange
	var status string
	movedNow := false
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id int64
		c := StayChange{Ref: ref, Pricing: req.Pricing, Reason: req.Reason, StaffName: req.By.Name}
		err := tx.QueryRow(`SELECT b.id, b.status, b.room_id, r.number, b.check_in, b.check_out, b.total_kobo
			FROM bookings b JOIN rooms r ON r.id = b.room_id WHERE b.ref = ?`, ref).
			Scan(&id, &status, &c.OldRoomID, &c.OldRoom, &c.OldCheckIn, &c.OldCheckOut, &c.OldTotalKobo)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "confirmed" && status != "checked_in" {
			return &Error{"bad_state", "only booked or in-house stays can be changed, not a " + label(status) + " one"}
		}
		c.NewCheckIn, c.NewCheckOut, c.NewRoomID = c.OldCheckIn, c.OldCheckOut, c.OldRoomID
		if req.CheckIn != "" {
			c.NewCheckIn = req.CheckIn
		}
		if req.CheckOut != "" {
			c.NewCheckOut = req.CheckOut
		}
		if req.RoomID != 0 {
			c.NewRoomID = req.RoomID
		}
		nights, err := h.stay(c.NewCheckIn, c.NewCheckOut, false)
		if err != nil {
			return err
		}
		if status == "checked_in" {
			if c.NewCheckIn != c.OldCheckIn {
				return invalid("the guest is already in: only the departure date can change")
			}
			if c.NewCheckOut != c.OldCheckOut && c.NewCheckOut < today {
				return invalid("the departure date cannot be in the past")
			}
		} else if c.NewCheckIn != c.OldCheckIn && c.NewCheckIn < today {
			return invalid("the arrival date cannot be in the past")
		}
		now := h.now()
		isIn := status == "checked_in"
		was, stored, err := roomsOf(tx, id)
		if err != nil {
			return err
		}
		if isIn {
			was = asLived(was, c.OldRoomID, today)
		}
		from := req.From
		if from != "" {
			if _, err := time.Parse(dateLayout, from); err != nil {
				return invalid("the day of the move must be a date like 2026-01-31")
			}
			if req.RoomID == 0 {
				return invalid("choose the room to move to")
			}
			if isIn && from < today {
				return invalid("a move cannot be in the past")
			}
			if from >= c.NewCheckOut {
				return invalid("the move must be before the day of leaving")
			}
			if from <= c.NewCheckIn {
				from = "" // the whole stay
			}
		}

		// The new room, if any, must exist and be usable.
		var newType int64
		var active bool
		var hk string
		err = tx.QueryRow(`SELECT number, room_type_id, active, hk_status FROM rooms WHERE id = ?`, c.NewRoomID).
			Scan(&c.NewRoom, &newType, &active, &hk)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
			return invalid("unknown or inactive room")
		}
		if err != nil {
			return err
		}

		// Which room on which nights.
		rooms := fitRooms(was, c.NewCheckIn, c.NewCheckOut)
		to := StayRoom{RoomID: c.NewRoomID, Number: c.NewRoom, From: c.NewCheckIn, To: c.NewCheckOut}
		roomNow := c.OldRoomID // the room the guest is in once this is saved
		switch {
		case from != "":
			to.From, c.From = from, from
			rooms = moveFrom(rooms, to)
			if isIn && from == today {
				roomNow = c.NewRoomID
			}
		case req.RoomID == 0 || c.NewRoomID == c.OldRoomID && !isIn && len(rooms) == 1:
		case c.NewRoomID != c.OldRoomID && isIn:
			// Nights already slept stay in the old room's history.
			roomNow = c.NewRoomID
			if today > c.NewCheckIn {
				if to.From, c.From = today, today; today < c.NewCheckOut {
					rooms = moveFrom(rooms, to)
				}
			} else {
				rooms = []StayRoom{to}
			}
		case c.NewRoomID != c.OldRoomID:
			rooms = []StayRoom{to}
		}
		if !isIn {
			roomNow = rooms[0].RoomID
		}
		moving := roomNow != c.OldRoomID
		datesSame := c.NewCheckIn == c.OldCheckIn && c.NewCheckOut == c.OldCheckOut
		if datesSame && !moving && sameStayRooms(rooms, was) && req.Pricing == "keep" {
			return invalid("nothing to change")
		}
		if c.NewRoomID != c.OldRoomID && hk == "out_of_order" {
			return invalid("room %s is out of order", c.NewRoom)
		}

		// Rule 3: the room must be free for every night still to come.
		// For a guest already in, past nights are history.
		start := c.NewCheckIn
		if isIn {
			start = maxDate(start, today)
		}
		if isIn && moving {
			if err := roomStillOccupied(tx, c.NewRoomID, id); err != nil {
				return err
			}
			if preview && notReady(hk) {
				c.NotReady = "Room " + c.NewRoom + " " + notReadyWords[hk] + "."
			} else if err := h.roomNotReady(tx, now, c.NewRoomID, ref, req.Override); err != nil {
				return err
			}
		}
		if err := roomsFree(tx, rooms, start, ts(now), id); err != nil {
			return err
		}

		// The price of the new stay.
		pricing := req.Pricing
		if c.From != "" {
			pricing = "keep" // the whole stay first, then the nights after the move
		}
		switch pricing {
		case "rate":
			c.NewTotalKobo = req.RateKobo * int64(nights)
		case "list":
			if _, c.NewTotalKobo, err = priceStay(tx, newType, c.NewCheckIn, c.NewCheckOut); err != nil {
				return err
			}
		default: // keep
			// Added nights cost what the room they are spent in costs.
			typeOf := func(s StayRoom) (id int64, err error) {
				err = tx.QueryRow(`SELECT room_type_id FROM rooms WHERE id = ?`, s.RoomID).Scan(&id)
				return id, err
			}
			firstType, err := typeOf(rooms[0])
			if err != nil {
				return err
			}
			lastType, err := typeOf(rooms[len(rooms)-1])
			if err != nil {
				return err
			}
			oldNights := nightsBetween(c.OldCheckIn, c.OldCheckOut)
			keepFrom, keepTo := maxDate(c.OldCheckIn, c.NewCheckIn), minDate(c.OldCheckOut, c.NewCheckOut)
			kept := 0
			if keepFrom < keepTo {
				kept = nightsBetween(keepFrom, keepTo)
			} else {
				keepFrom, keepTo = c.NewCheckIn, c.NewCheckIn // no night in common
			}
			removed := int64(oldNights - kept)
			// Removed nights go at the stay's average rate, rounded to the kobo.
			total := c.OldTotalKobo - (c.OldTotalKobo*removed*2+int64(oldNights))/(2*int64(oldNights))
			for i, add := range [][2]string{{c.NewCheckIn, keepFrom}, {keepTo, c.NewCheckOut}} {
				if add[0] < add[1] {
					_, p, err := priceStay(tx, []int64{firstType, lastType}[i], add[0], add[1])
					if err != nil {
						return err
					}
					total += p
				}
			}
			c.NewTotalKobo = total
		}
		if c.From != "" && c.From < c.NewCheckOut && req.Pricing != "keep" {
			after := int64(nightsBetween(c.From, c.NewCheckOut))
			before := c.NewTotalKobo - (c.NewTotalKobo*after*2+int64(nights))/(2*int64(nights))
			rest := req.RateKobo * after
			if req.Pricing == "list" {
				if _, rest, err = priceStay(tx, newType, c.From, c.NewCheckOut); err != nil {
					return err
				}
			}
			c.NewTotalKobo = before + rest
		}
		out = c
		if preview {
			return errPreview
		}

		if _, err := tx.Exec(`UPDATE bookings SET check_in = ?, check_out = ?, room_id = ?, total_kobo = ?, updated_at = ?
			WHERE id = ?`, c.NewCheckIn, c.NewCheckOut, roomNow, c.NewTotalKobo, ts(now), id); err != nil {
			return err
		}
		if stored || len(rooms) > 1 || rooms[0].RoomID != roomNow {
			if err := keepRooms(tx, now, id, roomNow, rooms, stored); err != nil {
				return err
			}
		}
		if err := logChange(tx, now, "bookings", id); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO stay_changes (booking_id, old_room_id, new_room_id, old_check_in, old_check_out,
			new_check_in, new_check_out, old_total_kobo, new_total_kobo, pricing, reason, staff_id, staff_name, created_at, from_date)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, c.OldRoomID, c.NewRoomID, c.OldCheckIn, c.OldCheckOut,
			c.NewCheckIn, c.NewCheckOut, c.OldTotalKobo, c.NewTotalKobo, c.Pricing, c.Reason, req.By.ID, req.By.Name, ts(now), c.From)
		if err != nil {
			return err
		}
		out.ID, _ = res.LastInsertId()
		out.CreatedAt = ts(now)
		if err := logChange(tx, now, "stay_changes", out.ID); err != nil {
			return err
		}
		// A guest moved out of a room leaves it to be cleaned.
		if isIn && moving {
			movedNow = true
			if _, err := tx.Exec(`UPDATE rooms SET hk_status = 'dirty', updated_at = ? WHERE id = ? AND hk_status != 'out_of_order'`,
				ts(now), c.OldRoomID); err != nil {
				return err
			}
			return logChange(tx, now, "rooms", c.OldRoomID)
		}
		return nil
	})
	if errors.Is(err, errPreview) {
		return out, nil
	}
	if err != nil {
		return StayChange{}, err
	}
	if movedNow {
		h.roomEvent(out.OldRoomID, "check_out")
		h.roomEvent(out.NewRoomID, "check_in")
	}
	return out, nil
}

func label(s string) string { return strings.ReplaceAll(s, "_", " ") }

func stayChanges(q queryer, bookingID int64) ([]StayChange, error) {
	rows, err := q.Query(`SELECT c.id, c.old_room_id, c.new_room_id, COALESCE(o.number, ''), COALESCE(n.number, ''),
		c.old_check_in, c.old_check_out, c.new_check_in, c.new_check_out, c.old_total_kobo, c.new_total_kobo,
		c.pricing, c.reason, c.staff_name, c.created_at, c.from_date
		FROM stay_changes c LEFT JOIN rooms o ON o.id = c.old_room_id LEFT JOIN rooms n ON n.id = c.new_room_id
		WHERE c.booking_id = ? ORDER BY c.id`, bookingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StayChange{}
	for rows.Next() {
		var c StayChange
		if err := rows.Scan(&c.ID, &c.OldRoomID, &c.NewRoomID, &c.OldRoom, &c.NewRoom, &c.OldCheckIn, &c.OldCheckOut,
			&c.NewCheckIn, &c.NewCheckOut, &c.OldTotalKobo, &c.NewTotalKobo, &c.Pricing, &c.Reason, &c.StaffName,
			&c.CreatedAt, &c.From); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- check-out time and late check-out ----

// CheckoutRules are the hotel's check-in and check-out times and its late
// check-out fee: either a fixed amount or a percentage of one night.
type CheckoutRules struct {
	CheckInTime  string `json:"check_in_time"` // "14:00", hotel time
	CheckoutTime string `json:"checkout_time"` // "12:00", hotel time
	LateFeeKobo  int64  `json:"late_fee_kobo"`
	LateFeePct   int    `json:"late_fee_pct"`
}

// CheckoutRules reads the rules from the hotel profile.
func (h *Hotel) CheckoutRules(ctx context.Context) (CheckoutRules, error) {
	var r CheckoutRules
	err := h.db.QueryRowContext(ctx, `SELECT check_in_time, checkout_time, late_fee_kobo, late_fee_pct
		FROM hotel_profile WHERE id = 1`).Scan(&r.CheckInTime, &r.CheckoutTime, &r.LateFeeKobo, &r.LateFeePct)
	return r, err
}

// SetCheckoutRules saves the check-out time and late fee.
func (h *Hotel) SetCheckoutRules(ctx context.Context, r CheckoutRules) (CheckoutRules, error) {
	if r.CheckInTime == "" {
		r.CheckInTime = "14:00" // callers from before check-in time existed
	}
	if !validClock(r.CheckInTime) {
		return r, invalid("check-in time must look like 14:00")
	}
	if !validClock(r.CheckoutTime) {
		return r, invalid("check-out time must look like 12:00")
	}
	if r.LateFeeKobo < 0 || r.LateFeePct < 0 || r.LateFeePct > 100 {
		return r, invalid("the late check-out fee must be an amount, or a percentage from 0 to 100")
	}
	if r.LateFeeKobo > 0 && r.LateFeePct > 0 {
		return r, invalid("choose either a fixed late check-out fee or a percentage, not both")
	}
	return r, h.updateProfile(ctx, "check_in_time = ?, checkout_time = ?, late_fee_kobo = ?, late_fee_pct = ?",
		r.CheckInTime, r.CheckoutTime, r.LateFeeKobo, r.LateFeePct)
}

const lateCheckoutRef = "late-checkout"

// LateCheckout adds the hotel's late check-out fee to an in-house guest's
// bill, once per stay. A percentage fee is of the stay's average night,
// rounded to the nearest naira.
func (h *Hotel) LateCheckout(ctx context.Context, ref string, by Actor) (Folio, error) {
	rules, err := h.CheckoutRules(ctx)
	if err != nil {
		return Folio{}, err
	}
	if rules.LateFeeKobo == 0 && rules.LateFeePct == 0 {
		return Folio{}, invalid("set the late check-out fee under Setup first")
	}
	err = h.write(ctx, func(tx *sql.Tx) error {
		var id, total int64
		var status, in, out string
		err := tx.QueryRow(`SELECT id, status, check_in, check_out, total_kobo FROM bookings WHERE ref = ?`, ref).
			Scan(&id, &status, &in, &out, &total)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "checked_in" {
			return &Error{"bad_state", "late check-out is only for guests who are in"}
		}
		var one int
		err = tx.QueryRow(`SELECT 1 FROM folio_lines WHERE booking_id = ? AND reference = ? AND voided = 0`, id, lateCheckoutRef).Scan(&one)
		if err == nil {
			return &Error{"conflict", "late check-out is already on the bill"}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		fee, desc := rules.LateFeeKobo, "Late check-out"
		if fee == 0 {
			night := total / int64(max(nightsBetween(in, out), 1))
			fee = (night*int64(rules.LateFeePct) + 5000) / 10000 * 100
			desc = fmt.Sprintf("Late check-out (%d%% of a night)", rules.LateFeePct)
		}
		if fee <= 0 {
			return invalid("the late check-out fee for this stay is zero")
		}
		if err := h.insertLine(tx, h.now(), id, FolioLine{Kind: "charge", Description: desc, AmountKobo: fee,
			Reference: lateCheckoutRef}, by); err != nil {
			return err
		}
		return h.bookingEvent(tx, h.now(), EventLateCheckout, id, ref, desc+": "+nairaText(fee)+", by "+by.Name)
	})
	if err != nil {
		return Folio{}, err
	}
	return h.Folio(ctx, ref)
}

// overstaying reports whether an in-house guest is past their check-out:
// a departure date before today, or today after the check-out time.
func overstaying(b Booking, today, nowHM, checkoutTime string) bool {
	return b.Status == "checked_in" && (b.CheckOut < today || (b.CheckOut == today && nowHM > checkoutTime))
}
