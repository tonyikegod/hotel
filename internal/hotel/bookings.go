package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Guest details captured with a booking.
type Guest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Email string `json:"email"`
}

// Booking as shown to staff, owners and guests.
type Booking struct {
	ID            int64  `json:"id"`
	Ref           string `json:"ref"`
	RoomID        int64  `json:"room_id"`
	RoomNumber    string `json:"room_number"`
	RoomTypeID    int64  `json:"room_type_id"`
	RoomType      string `json:"room_type"`
	GuestID       int64  `json:"guest_id"`
	Guest         Guest  `json:"guest"`
	CheckIn       string `json:"check_in"`
	CheckOut      string `json:"check_out"`
	Status        string `json:"status"`
	Source        string `json:"source"`
	HoldExpiresAt string `json:"hold_expires_at,omitempty"`
	TotalKobo     int64  `json:"total_kobo"`
	PaymentRef    string `json:"payment_ref,omitempty"`
	CancelReason  string `json:"cancel_reason,omitempty"`
	// CancelFeeKobo is what the hotel kept from a cancelled or no-show
	// booking under its cancellation rule (T64).
	CancelFeeKobo int64  `json:"cancel_fee_kobo,omitempty"`
	CreatedAt     string `json:"created_at"`
	// ArrivedAt is when a guest whose room wasn't ready came in (UTC);
	// RoomStatus is the room's cleaning status now (T102).
	ArrivedAt  string `json:"arrived_at,omitempty"`
	RoomStatus string `json:"room_status,omitempty"`
	// GroupID and GroupName are set for a room booked as part of a group.
	GroupID   int64  `json:"group_id,omitempty"`
	GroupName string `json:"group_name,omitempty"`
	// Taxes on the room charge, and room + taxes (single-booking views only).
	TaxKobo        int64 `json:"tax_kobo,omitempty"`
	GrandTotalKobo int64 `json:"grand_total_kobo,omitempty"`
	// Rooms are set when several rooms were booked online together (T160):
	// this is then their Stay, and Ref the group's code.
	Rooms []Booking `json:"rooms,omitempty"`
}

// HoldRequest is an online booking attempt. RequestID makes it idempotent:
// sending the same request twice returns the same hold.
type HoldRequest struct {
	Adults   int `json:"adults,omitempty"`
	Children int `json:"children,omitempty"`
	// A submitted total can only reject a stale quote. It never sets a rate.
	QuotedKobo *int64 `json:"quoted_kobo,omitempty"`
	RequestID  string `json:"request_id"`
	RoomTypeID int64  `json:"room_type_id"`
	CheckIn    string `json:"check_in"`
	CheckOut   string `json:"check_out"`
	Guest      Guest  `json:"guest"`
	// TransferMinutes holds the room this long while the guest pays into the
	// hotel's own bank account (T73), instead of the usual few minutes. A
	// hotel PC on an older version ignores it and holds the usual time.
	TransferMinutes int `json:"transfer_minutes,omitempty"`
}

// MaxTransferMinutes is the longest a room can wait for a bank transfer.
const MaxTransferMinutes = 48 * 60

// TransferRef is the payment reference of a booking's bank transfer (T73).
// It is made from the booking, so the owner's dashboard and the front desk
// confirming the same transfer put it on the bill once (rule 9).
func TransferRef(bookingRef string) string { return "TRF-" + bookingRef }

func isTransferRef(ref string) bool { return strings.HasPrefix(ref, "TRF-BK-") }

// DeskBooking is a booking made by staff at the front desk.
type DeskBooking struct {
	RoomID   int64  `json:"room_id"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	Guest    Guest  `json:"guest"`
	// RateKobo per night; 0 means the room type's rate.
	RateKobo int64 `json:"rate_kobo"`
	// CheckInNow books and checks the guest in straight away (walk-in).
	CheckInNow bool `json:"check_in_now"`
	// Override checks the guest in although the room isn't clean yet,
	// because a manager agreed (T102).
	Override *RoomOverride `json:"-"`
	// Arrived books the room and records that the guest is here, waiting
	// for it to be cleaned (T102). For a stay that starts today.
	Arrived bool `json:"arrived"`
	// Optional payment taken at booking time.
	DepositKobo   int64  `json:"deposit_kobo"`
	DepositMethod string `json:"deposit_method"`
	// Registration details, optional unless the guest is checked in now and
	// the hotel has made some of them compulsory.
	Registration *Registration `json:"registration,omitempty"`
	// GuestID books a returning guest on their existing profile; Guest then
	// updates their name and contact details.
	GuestID int64 `json:"guest_id,omitempty"`
	// GroupID adds the room to an existing group booking (T11).
	GroupID int64 `json:"group_id,omitempty"`
	By      Actor `json:"-"`
}

// TypeAvailability is a room type with how many rooms are free.
type TypeAvailability struct {
	RoomType
	Free         int   `json:"free"`
	Nights       int   `json:"nights"`
	TotalKobo    int64 `json:"total_kobo"`     // room charge for the stay
	AvgNightKobo int64 `json:"avg_night_kobo"` // TotalKobo / Nights
	TaxKobo      int64 `json:"tax_kobo"`
	GrandKobo    int64 `json:"grand_kobo"` // what the guest pays
}

// A booking blocks its room when it is confirmed, checked in, or an
// unexpired hold. The single "?" is the current time.
const blocking = `(b.status IN ('confirmed','checked_in') OR (b.status = 'hold' AND b.hold_expires_at > ?))`

// Two stays overlap when each starts before the other ends. Check-out day is
// free for the next guest. For online sales, a guest still checked in after
// their check-out (overstaying, as in overstaying()) goes on occupying the
// room until tomorrow, so tonight isn't sold online under them (T64); the
// front desk can see the room, and roomStillOccupied stops a check-in.
// Arguments: the stay's check-out, then stillIn's cutoff and tomorrow, then
// its check-in.
const overlaps = `b.check_in < ? AND MAX(b.check_out, CASE WHEN b.status = 'checked_in' AND b.check_out <= ? THEN ? ELSE '' END) > ?`

// stillIn gives overlaps' two dates for the moment now (a UTC timestamp):
// a checked-in stay whose check-out is on or before cutoff is overstaying
// (the departure date has passed, or it is today and the check-out time
// has passed), and runs to tomorrow. Not online: no cutoff, so overstays
// don't count.
func stillIn(q queryer, now string, online bool) (cutoff, tomorrow string, err error) {
	if !online {
		return "", "", nil
	}
	t, err := time.Parse(time.RFC3339, now)
	if err != nil {
		return "", "", err
	}
	t = t.In(lagosLoc)
	var checkoutTime string
	if err := q.QueryRow(`SELECT checkout_time FROM hotel_profile WHERE id = 1`).Scan(&checkoutTime); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	today := t.Format(dateLayout)
	cutoff = t.AddDate(0, 0, -1).Format(dateLayout)
	if checkoutTime != "" && t.Format("15:04") > checkoutTime {
		cutoff = today
	}
	return cutoff, t.AddDate(0, 0, 1).Format(dateLayout), nil
}

const noCalendarBlock = `NOT EXISTS (SELECT 1 FROM room_blocks x WHERE x.room_id=r.id AND x.check_in<? AND x.check_out>?)`

// Availability counts free rooms per room type for a stay.
func (h *Hotel) Availability(ctx context.Context, checkIn, checkOut string, onlineOnly bool) ([]TypeAvailability, error) {
	nights, err := h.stay(checkIn, checkOut, onlineOnly)
	if err != nil {
		return nil, err
	}
	now := ts(h.now())
	cutoff, tomorrow, err := stillIn(h.db, now, onlineOnly)
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `
		SELECT rt.id, rt.name, rt.description, rt.capacity, rt.rate_kobo, rt.weekend_rate_kobo, rt.sell_online, rt.bed, rt.features,
		  (SELECT COUNT(*) FROM rooms r
		    WHERE r.room_type_id = rt.id AND r.active = 1 AND r.hk_status != 'out_of_order'
		      AND `+noCalendarBlock+` AND NOT EXISTS (SELECT 1 FROM stay_rooms b
		        WHERE b.room_id = r.id AND `+overlaps+` AND `+blocking+`))
		FROM room_types rt
		WHERE (? = 0 OR rt.sell_online = 1)
		ORDER BY rt.rate_kobo, rt.id`, checkOut, checkIn, checkOut, cutoff, tomorrow, checkIn, now, onlineOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TypeAvailability
	for rows.Next() {
		var a TypeAvailability
		var features string
		if err := rows.Scan(&a.ID, &a.Name, &a.Description, &a.Capacity, &a.RateKobo, &a.WeekendRateKobo, &a.SellOnline, &a.Bed, &features, &a.Free); err != nil {
			return nil, err
		}
		a.Features = splitFeatures(features)
		a.Nights = nights
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		q, err := h.QuoteStay(ctx, out[i].ID, checkIn, checkOut)
		if err != nil {
			return nil, err
		}
		out[i].TotalKobo, out[i].TaxKobo, out[i].GrandKobo = q.RoomKobo, q.TaxKobo, q.GrandKobo
		out[i].AvgNightKobo = q.RoomKobo / int64(nights)
	}
	return out, nil
}

// FreeOfType counts the rooms of a type free online for a stay: as
// Availability counts them, for one type.
func (h *Hotel) FreeOfType(ctx context.Context, typeID int64, checkIn, checkOut string) (int, error) {
	now := ts(h.now())
	cutoff, tomorrow, err := stillIn(h.db, now, true)
	if err != nil {
		return 0, err
	}
	var n int
	err = h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM rooms r
		WHERE r.room_type_id = ? AND r.active = 1 AND r.hk_status != 'out_of_order'
		  AND `+noCalendarBlock+` AND NOT EXISTS (SELECT 1 FROM stay_rooms b
		    WHERE b.room_id = r.id AND `+overlaps+` AND `+blocking+`)`, typeID, checkOut, checkIn, checkOut, cutoff, tomorrow, checkIn, now).Scan(&n)
	return n, err
}

// NextFree is the first check-in day after from, within days, on which a
// room of the type is free online for the same number of nights; "" when
// there is none (T126: "Free again from Friday" when dates are sold out).
func (h *Hotel) NextFree(ctx context.Context, typeID int64, from string, nights, days int) (string, error) {
	d, err := time.Parse("2006-01-02", from)
	if err != nil {
		return "", invalid("dates look like 2026-12-24")
	}
	for i := 1; i <= days; i++ {
		in := d.AddDate(0, 0, i)
		n, err := h.FreeOfType(ctx, typeID, in.Format("2006-01-02"), in.AddDate(0, 0, nights).Format("2006-01-02"))
		if err != nil {
			return "", err
		}
		if n > 0 {
			return in.Format("2006-01-02"), nil
		}
	}
	return "", nil
}

// freeRoomOfType picks a free room of a type for an online booking (Hold,
// Confirm): a room with an overstaying guest isn't free.
func freeRoomOfType(tx *sql.Tx, typeID int64, in, out, now string, excludeBooking int64) (int64, error) {
	var id int64
	cutoff, tomorrow, err := stillIn(tx, now, true)
	if err != nil {
		return 0, err
	}
	err = tx.QueryRow(`SELECT r.id FROM rooms r
		WHERE r.room_type_id = ? AND r.active = 1 AND r.hk_status != 'out_of_order'
		  AND `+noCalendarBlock+` AND NOT EXISTS (SELECT 1 FROM stay_rooms b
		    WHERE b.room_id = r.id AND b.id != ? AND `+overlaps+` AND `+blocking+`)
		ORDER BY r.number LIMIT 1`, typeID, out, in, excludeBooking, out, cutoff, tomorrow, in, now).Scan(&id)
	return id, err
}

func roomIsFree(tx *sql.Tx, roomID int64, in, out, now string, excludeBooking int64) (bool, error) {
	return roomFree(tx, roomID, in, out, now, excludeBooking, false)
}

// roomFree is roomIsFree; online also counts an overstaying guest.
func roomFree(tx *sql.Tx, roomID int64, in, out, now string, excludeBooking int64, online bool) (bool, error) {
	var one int
	cutoff, tomorrow, err := stillIn(tx, now, online)
	if err != nil {
		return false, err
	}
	err = tx.QueryRow(`SELECT 1 FROM room_blocks WHERE room_id=? AND check_in<? AND check_out>? UNION ALL SELECT 1 FROM stay_rooms b
		WHERE b.room_id = ? AND b.id != ? AND `+overlaps+` AND `+blocking+` LIMIT 1`,
		roomID, out, in, roomID, excludeBooking, out, cutoff, tomorrow, in, now).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return false, err
}

// roomStillOccupied refuses to put a guest into a room where another guest
// is still checked in, such as one who has not left by check-out time.
func roomStillOccupied(tx *sql.Tx, roomID, exceptBooking int64) error {
	var guest, number string
	err := tx.QueryRow(`SELECT g.name, r.number FROM bookings b JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id
		WHERE b.room_id = ? AND b.status = 'checked_in' AND b.id != ? LIMIT 1`, roomID, exceptBooking).Scan(&guest, &number)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &Error{"room_occupied", "room " + number + " still has a guest checked in (" + guest +
		"). Check them out first, or choose another room."}
}

func validGuest(g Guest) (Guest, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.Phone = strings.TrimSpace(g.Phone)
	g.Email = strings.TrimSpace(g.Email)
	if g.Name == "" {
		return g, invalid("guest name is required")
	}
	if g.Phone == "" && g.Email == "" {
		return g, invalid("guest phone or email is required")
	}
	if len(g.Name) > 120 || len(g.Phone) > 40 || len(g.Email) > 160 {
		return g, invalid("guest details are too long")
	}
	return g, nil
}

func insertGuest(tx *sql.Tx, now time.Time, g Guest, d GuestDetails) (int64, error) {
	res, err := tx.Exec(`INSERT INTO guests (name, phone, email, id_type, id_number, nationality, address, company,
		phone_key, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		g.Name, g.Phone, g.Email, d.IDType, d.IDNumber, d.Nationality, d.Address, d.Company, phoneKey(g.Phone), ts(now))
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	return id, logChange(tx, now, "guests", id)
}

// Hold reserves a room of the requested type for ttl while the guest pays.
// This is the only way an online booking starts, and it runs on whichever
// machine is the hotel's source of truth.
func (h *Hotel) Hold(ctx context.Context, req HoldRequest, ttl time.Duration) (Booking, error) {
	if req.RequestID == "" || len(req.RequestID) > 100 {
		return Booking{}, invalid("request_id is required")
	}
	guest, err := validGuest(req.Guest)
	if err != nil {
		return Booking{}, err
	}
	if _, err := h.stay(req.CheckIn, req.CheckOut, true); err != nil {
		return Booking{}, err
	}
	if req.Adults == 0 {
		req.Adults = 1
	} // earlier clients
	if req.Adults < 1 || req.Adults > 20 || req.Children < 0 || req.Children > 20 {
		return Booking{}, invalid("adults must be 1 to 20 and children 0 to 20")
	}
	transfer := req.TransferMinutes > 0
	if transfer {
		ttl = time.Duration(min(req.TransferMinutes, MaxTransferMinutes)) * time.Minute
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		var same bool
		err := tx.QueryRow(`SELECT b.id, r.room_type_id=? AND b.check_in=? AND b.check_out=?
 AND b.adults=? AND b.children=? AND g.name=? AND g.phone=? AND g.email=?
 FROM bookings b JOIN rooms r ON b.room_id=r.id JOIN guests g ON b.guest_id=g.id
 WHERE b.request_id=?`, req.RoomTypeID, req.CheckIn, req.CheckOut, req.Adults, req.Children, guest.Name, guest.Phone, guest.Email, req.RequestID).Scan(&id, &same)
		if err == nil {
			if !same {
				return &Error{Code: "conflict", Msg: "This request was used for a different stay. Check the original booking before trying again."}
			}
			if !transfer {
				return nil // already handled: return the same hold
			}
			// The guest went back and chose a bank transfer instead: the same
			// hold, for longer. Anything no longer held is left alone.
			now := h.now()
			res, err := tx.Exec(`UPDATE bookings SET payment_ref = 'TRF-' || ref, hold_expires_at = ?, updated_at = ?
				WHERE id = ? AND status = 'hold' AND hold_expires_at > ? AND payment_ref = ''`, ts(now.Add(ttl)), ts(now), id, ts(now))
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
			return logChange(tx, now, "bookings", id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var sellOnline bool
		var capacity int
		err = tx.QueryRow(`SELECT sell_online, capacity FROM room_types WHERE id = ?`, req.RoomTypeID).Scan(&sellOnline, &capacity)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !sellOnline) {
			return invalid("that room type cannot be booked online")
		}
		if err != nil {
			return err
		}
		if req.Adults+req.Children > capacity {
			return invalid("This room sleeps up to %d guests. Choose a larger room or change the guest count.", capacity)
		}
		_, total, err := priceStay(tx, req.RoomTypeID, req.CheckIn, req.CheckOut)
		if err != nil {
			return err
		}
		if req.QuotedKobo != nil {
			_, tax, e := computeTaxes(tx, req.CheckIn, total, 0, 0, 0)
			if e != nil {
				return e
			}
			if *req.QuotedKobo != total+tax {
				return &Error{Code: "conflict", Msg: "The price has changed. Review the new total before booking."}
			}
		}
		now := h.now()
		roomID, err := freeRoomOfType(tx, req.RoomTypeID, req.CheckIn, req.CheckOut, ts(now), 0)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSoldOut
		}
		if err != nil {
			return err
		}
		guestID, err := insertGuest(tx, now, guest, GuestDetails{})
		if err != nil {
			return err
		}
		ref, err := newRef(tx)
		if err != nil {
			return err
		}
		payRef := ""
		if transfer {
			payRef = TransferRef(ref)
		}
		res, err := tx.Exec(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source,
			hold_expires_at, total_kobo, request_id, payment_ref, adults, children, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'hold', 'online', ?, ?, ?, ?, ?, ?, ?, ?)`,
			ref, roomID, guestID, req.CheckIn, req.CheckOut, ts(now.Add(ttl)),
			total, req.RequestID, payRef, req.Adults, req.Children, ts(now), ts(now))
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return logChange(tx, now, "bookings", id)
	})
	if err != nil {
		return Booking{}, err
	}
	return h.bookingBy(ctx, "b.id = ?", id)
}

// Confirm turns a hold into a confirmed booking once the guest has paid (or
// chosen to pay at the hotel). If the payment arrives after the hold expired,
// the room is kept if it is still free; otherwise another free room of the
// same type is used; otherwise the booking is marked for refund.
//
// paidKobo > 0 records the online payment on the guest's bill in the same
// step, so a payment can never be lost between two writes.
func (h *Hotel) Confirm(ctx context.Context, ref, paymentRef string, paidKobo int64) (Booking, error) {
	return h.ConfirmBy(ctx, ref, paymentRef, paidKobo, Actor{Name: "online"})
}

// ConfirmTransfer is the front desk saying a guest's bank transfer has
// arrived (T73). It works on the hotel PC with the internet down; the VPS
// learns of it from the change log and texts the guest.
func (h *Hotel) ConfirmTransfer(ctx context.Context, ref string, receivedKobo int64, by Actor) (Folio, error) {
	f, err := h.Folio(ctx, ref)
	if err != nil {
		return f, err
	}
	if !isTransferRef(f.Booking.PaymentRef) {
		return f, invalid("this booking isn't waiting for a bank transfer")
	}
	if f.Booking.Status == "hold" {
		if receivedKobo <= 0 || receivedKobo > f.BalanceKobo {
			return f, &Error{"invalid", "enter the amount that arrived, up to " + nairaText(f.BalanceKobo)}
		}
		if _, err := h.ConfirmBy(ctx, ref, f.Booking.PaymentRef, receivedKobo, by); err != nil {
			return f, err
		}
	} else if f.Booking.Status != "confirmed" {
		return f, ErrNotHeld
	}
	return h.Folio(ctx, ref)
}

// ConfirmBy is Confirm, naming who took the payment on the bill.
func (h *Hotel) ConfirmBy(ctx context.Context, ref, paymentRef string, paidKobo int64, by Actor) (Booking, error) {
	if isGroupRef(ref) {
		return h.confirmRooms(ctx, ref, paymentRef, paidKobo, by)
	}
	lost := false
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id, roomID, typeID int64
		var status, in, out, reason string
		err := tx.QueryRow(`SELECT b.id, b.room_id, r.room_type_id, b.status, b.check_in, b.check_out,
				b.cancel_reason
			FROM bookings b JOIN rooms r ON r.id = b.room_id WHERE b.ref = ?`, ref).
			Scan(&id, &roomID, &typeID, &status, &in, &out, &reason)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		now := h.now()
		if paidKobo > 0 {
			if err := recordOnlinePayment(tx, now, id, paidKobo, paymentRef, by); err != nil {
				return err
			}
		}
		switch {
		case status == "confirmed" || status == "checked_in" || status == "checked_out":
			return nil // already confirmed: confirming twice is harmless
		case status == "hold":
		case status == "cancelled" && reason == "hold_expired":
		case status == "cancelled" && reason == "released" && paidKobo > 0 && isTransferRef(paymentRef):
			// The transfer came after the time to pay ran out: keep the room if it's still free.
		default:
			if paidKobo > 0 {
				// Paid, but the booking was cancelled meanwhile. The payment is
				// on the bill (negative balance), so staff see a refund is due.
				lost = true
				return nil
			}
			return ErrNotHeld
		}
		// An imported calendar block can arrive even while a hold is live.
		{
			free, err := roomFree(tx, roomID, in, out, ts(now), id, true)
			if err != nil {
				return err
			}
			if !free {
				other, err := freeRoomOfType(tx, typeID, in, out, ts(now), id)
				if errors.Is(err, sql.ErrNoRows) {
					lost = true
					_, err = tx.Exec(`UPDATE bookings SET status = 'cancelled', cancel_reason = 'paid_after_expiry',
						payment_ref = ?, hold_expires_at = NULL, updated_at = ? WHERE id = ?`, paymentRef, ts(now), id)
					if err != nil {
						return err
					}
					return logChange(tx, now, "bookings", id)
				}
				if err != nil {
					return err
				}
				roomID = other
			}
		}
		_, err = tx.Exec(`UPDATE bookings SET status = 'confirmed', room_id = ?, hold_expires_at = NULL,
			payment_ref = ?, cancel_reason = '', updated_at = ? WHERE id = ?`, roomID, paymentRef, ts(now), id)
		if err != nil {
			return err
		}
		if err := logChange(tx, now, "bookings", id); err != nil {
			return err
		}
		return h.notifyOnlineBooking(tx, now, id) // T27
	})
	if err != nil {
		return Booking{}, err
	}
	b, err := h.GetBooking(ctx, ref)
	if err == nil && lost {
		err = ErrHoldLost
	}
	return b, err
}

// Release cancels a hold (guest abandoned payment).
func (h *Hotel) Release(ctx context.Context, ref string) (Booking, error) {
	if isGroupRef(ref) {
		return h.releaseRooms(ctx, ref)
	}
	return h.transition(ctx, ref, []string{"hold"}, "cancelled", "released")
}

// ExpireHolds cancels holds whose time is up. Run it every few seconds.
func (h *Hotel) ExpireHolds(ctx context.Context) (int, error) {
	n := 0
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		rows, err := tx.Query(`SELECT id FROM bookings WHERE status = 'hold' AND hold_expires_at <= ?`, ts(now))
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
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE bookings SET status = 'cancelled', cancel_reason = 'hold_expired',
				updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", id); err != nil {
				return err
			}
		}
		n = len(ids)
		return nil
	})
	return n, err
}

// CreateDeskBooking books a specific room at the front desk.
func (h *Hotel) CreateDeskBooking(ctx context.Context, d DeskBooking) (Booking, error) {
	// A room added to a group with no guest named is booked under the
	// group's contact (filled in below).
	onContact := d.GroupID > 0 && d.GuestID == 0 && strings.TrimSpace(d.Guest.Name) == ""
	guest, err := validGuest(d.Guest)
	if onContact {
		guest, err = Guest{}, nil
	}
	if err != nil {
		return Booking{}, err
	}
	nights, err := h.stay(d.CheckIn, d.CheckOut, false)
	if err != nil {
		return Booking{}, err
	}
	if d.DepositKobo < 0 || (d.DepositKobo > 0 && !validMethod(d.DepositMethod)) {
		return Booking{}, invalid("deposit needs a payment method: cash, pos, transfer or other")
	}
	if d.RateKobo < 0 {
		return Booking{}, invalid("rate cannot be negative")
	}
	if d.Arrived && d.CheckIn != h.Today() {
		return Booking{}, invalid("a guest can only be recorded as waiting for a stay that starts today")
	}
	reg := Registration{StayDetails: StayDetails{Adults: 1}}
	if d.Registration != nil {
		if reg, err = validRegistration(*d.Registration); err != nil {
			return Booking{}, err
		}
	}
	if d.CheckInNow {
		required, err := h.RequiredRegistration(ctx)
		if err != nil {
			return Booking{}, err
		}
		if err := checkRegistration(reg, required); err != nil {
			return Booking{}, err
		}
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		if d.GroupID > 0 {
			var contact sql.NullInt64
			if err := tx.QueryRow(`SELECT guest_id FROM booking_groups WHERE id = ?`, d.GroupID).Scan(&contact); errors.Is(err, sql.ErrNoRows) {
				return invalid("that group doesn't exist")
			} else if err != nil {
				return err
			}
			if onContact {
				if !contact.Valid {
					return invalid("guest name is required")
				}
				d.GuestID = contact.Int64
			}
		}
		var err error
		id, _, err = h.bookRoom(tx, h.now(), d, guest, reg, nights, true)
		return err
	})
	if err != nil {
		return Booking{}, err
	}
	b, err := h.bookingBy(ctx, "b.id = ?", id)
	if err == nil && b.Status == "checked_in" {
		h.roomEvent(b.RoomID, "check_in")
	}
	return b, err
}

// bookRoom books one room inside a write transaction: the availability
// check and the insert happen together (rule 3). CreateDeskBooking books one
// room this way, CreateGroupBooking several. The guest details are already
// checked; d.GroupID, if set, must exist. alert records the usual "new
// booking" or "check-in" event; a group records one event for all its rooms.
func (h *Hotel) bookRoom(tx *sql.Tx, now time.Time, d DeskBooking, guest Guest, reg Registration, nights int, alert bool) (int64, string, error) {
	var typeID int64
	var active bool
	var hk, number string
	err := tx.QueryRow(`SELECT r.room_type_id, r.active, r.hk_status, r.number FROM rooms r WHERE r.id = ?`, d.RoomID).
		Scan(&typeID, &active, &hk, &number)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !active) {
		return 0, "", invalid("unknown or inactive room")
	}
	if err != nil {
		return 0, "", err
	}
	if hk == "out_of_order" {
		return 0, "", invalid("room %s is out of order", number)
	}
	// A rate typed at the desk overrides the price list for every night.
	total := d.RateKobo * int64(nights)
	if d.RateKobo == 0 {
		if _, total, err = priceStay(tx, typeID, d.CheckIn, d.CheckOut); err != nil {
			return 0, "", err
		}
	}
	free, err := roomIsFree(tx, d.RoomID, d.CheckIn, d.CheckOut, ts(now), 0)
	if err != nil {
		return 0, "", err
	}
	if !free {
		if d.GroupID > 0 {
			return 0, "", &Error{"conflict", "room " + number + " is no longer free for those dates"}
		}
		return 0, "", ErrConflict
	}
	if d.CheckInNow {
		if err := roomStillOccupied(tx, d.RoomID, 0); err != nil {
			return 0, "", err
		}
		if d.Override == nil { // with one, below: the log needs the booking code
			if err := h.roomNotReady(tx, now, d.RoomID, "", nil); err != nil {
				return 0, "", err
			}
		}
	}
	guestID := d.GuestID
	if guestID > 0 {
		if guest.Name != "" { // a group room on its contact leaves the guest as they are
			err = updateReturningGuest(tx, now, guestID, guest, reg.GuestDetails, d.Registration != nil)
		}
	} else {
		guestID, err = insertGuest(tx, now, guest, reg.GuestDetails)
	}
	if err != nil {
		return 0, "", err
	}
	ref, err := newRef(tx)
	if err != nil {
		return 0, "", err
	}
	status, checkedInAt := "confirmed", ""
	if d.CheckInNow {
		if d.Override != nil {
			if err := h.roomNotReady(tx, now, d.RoomID, ref, d.Override); err != nil {
				return 0, "", err
			}
		}
		status, checkedInAt = "checked_in", ts(now)
	}
	var group any
	if d.GroupID > 0 {
		group = d.GroupID
	}
	st := reg.StayDetails
	res, err := tx.Exec(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source,
		total_kobo, purpose, arriving_from, going_to, vehicle_plate, adults, children, checked_in_at, group_id,
		created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 'desk', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ref, d.RoomID, guestID, d.CheckIn, d.CheckOut, status, total, st.Purpose, st.ArrivingFrom, st.GoingTo,
		st.VehiclePlate, st.Adults, st.Children, checkedInAt, group, ts(now), ts(now))
	if err != nil {
		return 0, "", err
	}
	id, _ := res.LastInsertId()
	if d.Arrived && !d.CheckInNow {
		err = setArrived(tx, now, id)
	} else {
		err = logChange(tx, now, "bookings", id)
	}
	if err != nil {
		return 0, "", err
	}
	if alert {
		if d.CheckInNow { // a walk-in is checked in here, not through CheckIn
			err = h.checkInEvent(tx, now, id, ref)
		} else {
			err = h.bookingEvent(tx, now, EventDeskBooking, id, ref, "")
		}
		if err != nil {
			return 0, "", err
		}
	}
	if d.DepositKobo > 0 {
		if err := h.recordPayment(tx, now, id, d.DepositKobo, d.DepositMethod, "", "Deposit", d.By); err != nil {
			return 0, "", err
		}
	}
	return id, ref, nil
}

// CheckIn, CheckOut, Cancel and NoShow move a booking through its life.
// CheckIn refuses while registration fields the hotel requires are empty.
func (h *Hotel) CheckIn(ctx context.Context, ref string) (Booking, error) {
	return h.checkIn(ctx, ref, nil)
}

// CheckInOverride is CheckIn into a room that isn't clean yet, because a
// manager agreed (T102).
func (h *Hotel) CheckInOverride(ctx context.Context, ref string, ov *RoomOverride) (Booking, error) {
	return h.checkIn(ctx, ref, ov)
}

func (h *Hotel) checkIn(ctx context.Context, ref string, ov *RoomOverride) (Booking, error) {
	required, err := h.RequiredRegistration(ctx)
	if err != nil {
		return Booking{}, err
	}
	err = h.write(ctx, func(tx *sql.Tx) error {
		var id, roomID int64
		var status, checkIn string
		err := tx.QueryRow(`SELECT id, room_id, status, check_in FROM bookings WHERE ref = ?`, ref).Scan(&id, &roomID, &status, &checkIn)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "confirmed" {
			return &Error{"bad_state", "a " + status + " booking cannot become checked_in"}
		}
		// Checking in before the stay starts would put the guest in a room
		// for nights nobody booked, which can still be sold (T64). Move the
		// arrival to today first: that checks the room and prices the night.
		if today := h.Today(); checkIn > today {
			d, _ := time.Parse(dateLayout, checkIn)
			return &Error{"too_early", "this booking starts on " + d.Format("Mon 2 Jan") +
				". To check the guest in today, change the arrival date to today first"}
		}
		// Late for a stay that moves: they go straight to the room of tonight.
		list, _, err := roomsOf(tx, id)
		if err != nil {
			return err
		}
		roomID = roomOn(list, h.Today()).RoomID
		if err := roomStillOccupied(tx, roomID, id); err != nil {
			return err
		}
		if err := h.roomNotReady(tx, h.now(), roomID, ref, ov); err != nil {
			return err
		}
		reg, err := loadRegistration(tx, id)
		if err != nil {
			return err
		}
		if err := checkRegistration(reg, required); err != nil {
			return err
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE bookings SET status = 'checked_in', room_id = ?, checked_in_at = ?, hold_expires_at = NULL,
			updated_at = ? WHERE id = ?`, roomID, ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "bookings", id); err != nil {
			return err
		}
		return h.checkInEvent(tx, now, id, ref)
	})
	if err != nil {
		return Booking{}, err
	}
	b, err := h.GetBooking(ctx, ref)
	if err == nil {
		h.roomEvent(b.RoomID, "check_in")
	}
	return b, err
}

// CheckOut requires the bill to be settled unless force is set (manager
// override), and marks the room dirty for housekeeping.
func (h *Hotel) CheckOut(ctx context.Context, ref string, force bool) (Booking, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id, roomID int64
		var status string
		err := tx.QueryRow(`SELECT id, room_id, status FROM bookings WHERE ref = ?`, ref).Scan(&id, &roomID, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "checked_in" {
			return &Error{"bad_state", "a " + status + " booking cannot become checked_out"}
		}
		f, err := folioTotals(tx, id, status)
		if err != nil {
			return err
		}
		if f.BalanceKobo > 0 && !force {
			return &Error{"balance_due", "the guest still owes " + nairaText(f.BalanceKobo) + ". Take the payment first, then check out. Only an admin can check out a guest who still owes"}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE bookings SET status = 'checked_out', checked_out_at = ?, updated_at = ? WHERE id = ?`,
			ts(now), ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "bookings", id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE rooms SET dnd=0,hk_status=CASE WHEN hk_status='out_of_order' THEN hk_status ELSE 'dirty' END, updated_at = ? WHERE id = ?`, ts(now), roomID); err != nil {
			return err
		}
		if err := logChange(tx, now, "rooms", roomID); err != nil {
			return err
		}
		return h.bookingEvent(tx, now, EventCheckOut, id, ref, "")
	})
	if err != nil {
		return Booking{}, err
	}
	b, err := h.GetBooking(ctx, ref)
	if err == nil {
		h.roomEvent(b.RoomID, "check_out")
	}
	return b, err
}

func (h *Hotel) Cancel(ctx context.Context, ref, reason string) (Booking, error) {
	if reason == "" {
		reason = "cancelled_by_staff"
	}
	return h.transition(ctx, ref, []string{"hold", "confirmed"}, "cancelled", reason)
}

func (h *Hotel) NoShow(ctx context.Context, ref string) (Booking, error) {
	return h.transition(ctx, ref, []string{"confirmed"}, "no_show", "")
}

func (h *Hotel) transition(ctx context.Context, ref string, from []string, to, reason string) (Booking, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		var id int64
		var status string
		err := tx.QueryRow(`SELECT id, status FROM bookings WHERE ref = ?`, ref).Scan(&id, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		ok := false
		for _, f := range from {
			ok = ok || f == status
		}
		if !ok {
			return &Error{"bad_state", "a " + status + " booking cannot become " + to}
		}
		now := h.now()
		if _, err := tx.Exec(`UPDATE bookings SET status = ?, cancel_reason = ?, hold_expires_at = NULL,
			updated_at = ? WHERE id = ?`, to, reason, ts(now), id); err != nil {
			return err
		}
		// A booked stay that is cancelled or doesn't come keeps what the
		// hotel's cancellation rule says (T64). An unpaid hold keeps nothing.
		if status == "confirmed" && (to == "cancelled" || to == "no_show") {
			if err := keepOnCancel(tx, now, id); err != nil {
				return err
			}
		}
		return logChange(tx, now, "bookings", id)
	})
	if err != nil {
		return Booking{}, err
	}
	return h.GetBooking(ctx, ref)
}

const bookingSelect = `SELECT b.id, b.ref, b.room_id, r.number, r.room_type_id, t.name, b.guest_id,
	g.name, g.phone, g.email, b.check_in, b.check_out, b.status, b.source,
	COALESCE(b.hold_expires_at, ''), b.total_kobo, b.payment_ref, b.cancel_reason, b.cancel_fee_kobo, b.created_at,
	COALESCE(b.group_id, 0), COALESCE(bg.name, ''), b.arrived_at, r.hk_status
	FROM bookings b
	JOIN rooms r ON r.id = b.room_id
	JOIN room_types t ON t.id = r.room_type_id
	JOIN guests g ON g.id = b.guest_id
	LEFT JOIN booking_groups bg ON bg.id = b.group_id`

func scanBooking(s interface{ Scan(...any) error }) (Booking, error) {
	var b Booking
	err := s.Scan(&b.ID, &b.Ref, &b.RoomID, &b.RoomNumber, &b.RoomTypeID, &b.RoomType, &b.GuestID,
		&b.Guest.Name, &b.Guest.Phone, &b.Guest.Email, &b.CheckIn, &b.CheckOut, &b.Status, &b.Source,
		&b.HoldExpiresAt, &b.TotalKobo, &b.PaymentRef, &b.CancelReason, &b.CancelFeeKobo, &b.CreatedAt, &b.GroupID, &b.GroupName,
		&b.ArrivedAt, &b.RoomStatus)
	return b, err
}

func (h *Hotel) bookingBy(ctx context.Context, where string, arg any) (Booking, error) {
	b, err := scanBooking(h.db.QueryRowContext(ctx, bookingSelect+" WHERE "+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return b, ErrNotFound
	}
	if err == nil {
		h.fillTax(&b)
	}
	return b, err
}

// GetBooking finds a booking by its reference.
func (h *Hotel) GetBooking(ctx context.Context, ref string) (Booking, error) {
	return h.bookingBy(ctx, "b.ref = ?", ref)
}

// ListBookings returns bookings whose stay overlaps [from, to), optionally
// filtered by status, newest check-in first.
func (h *Hotel) ListBookings(ctx context.Context, from, to, status string) ([]Booking, error) {
	if _, err := h.stay(from, to, false); err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, bookingSelect+`
		WHERE b.check_in < ? AND b.check_out > ? AND (? = '' OR b.status = ?)
		ORDER BY b.check_in DESC, b.id DESC LIMIT 1000`, to, from, status, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Booking
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BookingsPage is one page of the bookings whose stay overlaps [from, to),
// newest check-in first, with the total that match (T95). Unlike
// ListBookings it has no cap: every booking in the dates can be reached. q
// matches the guest's name or phone, the booking code or the room.
func (h *Hotel) BookingsPage(ctx context.Context, from, to, status, q string, page, size int) (Paged[Booking], error) {
	out := Paged[Booking]{Items: []Booking{}}
	if _, err := h.stay(from, to, false); err != nil {
		return out, err
	}
	// "+b.check_in" keeps SQLite on the check-out index: stays that end after
	// the first date are the recent ones, while "check-in before the last
	// date" is nearly every booking the hotel ever had.
	where, args := `+b.check_in < ? AND b.check_out > ? AND (? = '' OR b.status = ?)`, []any{to, from, status, status}
	if q = strings.TrimSpace(q); q != "" {
		f := like(q)
		where += ` AND (g.name LIKE ? OR g.phone LIKE ? OR b.ref LIKE ? OR r.number LIKE ?)`
		args = append(args, f, f, f, f)
	}
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings b JOIN guests g ON g.id = b.guest_id
		JOIN rooms r ON r.id = b.room_id WHERE `+where, args...).Scan(&out.Total); err != nil {
		return out, err
	}
	var offset int
	out.Page, out.Size, offset = pageBounds(page, size, out.Total)
	// "+b.check_in" in the order too: sorting the month's stays is cheap,
	// walking the check-in index from the newest booking back to an old
	// month is not.
	rows, err := h.db.QueryContext(ctx, bookingSelect+` WHERE `+where+`
		ORDER BY +b.check_in DESC, b.id DESC LIMIT ? OFFSET ?`, append(args, out.Size, offset)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, b)
	}
	return out, rows.Err()
}

// FreeRooms lists the rooms that can be booked for a stay (front desk).
func (h *Hotel) FreeRooms(ctx context.Context, checkIn, checkOut string) ([]Room, error) {
	return h.FreeRoomsExcept(ctx, checkIn, checkOut, "")
}

// FreeRoomsExcept is FreeRooms ignoring one booking, so a stay being changed
// can see the rooms it could move to (its own room included).
func (h *Hotel) FreeRoomsExcept(ctx context.Context, checkIn, checkOut, exceptRef string) ([]Room, error) {
	if _, err := h.stay(checkIn, checkOut, false); err != nil {
		return nil, err
	}
	now := ts(h.now())
	cutoff, tomorrow, err := stillIn(h.db, now, false) // the desk sees who is still in
	if err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT r.id, r.number, r.room_type_id, t.name, r.active, r.hk_status, r.hk_note,
		EXISTS (SELECT 1 FROM bookings o WHERE o.room_id = r.id AND o.status = 'checked_in' AND o.ref != ?)
		FROM rooms r JOIN room_types t ON t.id = r.room_type_id
		WHERE r.active = 1 AND r.hk_status != 'out_of_order'
		  AND `+noCalendarBlock+` AND NOT EXISTS (SELECT 1 FROM stay_rooms b WHERE b.room_id = r.id AND b.ref != ? AND `+overlaps+` AND `+blocking+`)
		ORDER BY t.rate_kobo, r.number`, exceptRef, checkOut, checkIn, exceptRef, checkOut, cutoff, tomorrow, checkIn, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Room{}
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Number, &r.RoomTypeID, &r.TypeName, &r.Active, &r.HKStatus, &r.HKNote, &r.Occupied); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
