package hotel

// Several rooms booked online in one go (T160). The rooms are an ordinary
// group (groups.go), so the front desk checks in, moves and bills them as it
// always has. What is added here is the guest's side of it:
//   - every room is held in one transaction, or none is (rule 3);
//   - one code (GR-…) confirms, releases and finds all of them, and a payment
//     is shared out over their bills in the step that confirms them;
//   - if one room can't be kept once the guest has paid, none is confirmed
//     and the money shows as owed back, as it does for one room.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MaxOnlineRooms is the most rooms a guest can book online at once. Larger
// parties call the hotel, which can book up to MaxGroupRooms.
const MaxOnlineRooms = 5

// RoomWanted is one room of a HoldRoomsRequest.
type RoomWanted struct {
	RoomTypeID int64 `json:"room_type_id"`
	Adults     int   `json:"adults"`
	Children   int   `json:"children"`
	// Guest is who stays in the room, when it isn't the one booking.
	Guest string `json:"guest,omitempty"`
}

// HoldRoomsRequest is an online booking attempt for several rooms on the same
// dates. RequestID makes it idempotent, like HoldRequest's.
type HoldRoomsRequest struct {
	RequestID string       `json:"request_id"`
	CheckIn   string       `json:"check_in"`
	CheckOut  string       `json:"check_out"`
	Guest     Guest        `json:"guest"`
	Rooms     []RoomWanted `json:"rooms"`
	// The total the guest was shown for all the rooms, taxes included. It can
	// only refuse a price that has changed; it never sets one.
	QuotedKobo *int64 `json:"quoted_kobo"`
	// What the guest tells the front desk; both go in the group's notes.
	Arrival string `json:"arrival,omitempty"` // about when, as "18:00"
	Request string `json:"request,omitempty"`
}

// note is what the front desk reads on the group.
func (r HoldRoomsRequest) note() string {
	out := "Booked online."
	if r.Arrival != "" {
		out += " Arriving about " + r.Arrival + "."
	}
	if r.Request != "" {
		out += " Guest asks: " + r.Request
	}
	return out
}

func isGroupRef(ref string) bool { return strings.HasPrefix(ref, "GR-") }

// HoldRooms holds every room asked for while the guest pays, or none.
func (h *Hotel) HoldRooms(ctx context.Context, req HoldRoomsRequest, ttl time.Duration) (Booking, error) {
	if req.RequestID == "" || len(req.RequestID) > 90 {
		return Booking{}, invalid("request_id is required")
	}
	guest, err := validGuest(req.Guest)
	if err != nil {
		return Booking{}, err
	}
	if _, err := h.stay(req.CheckIn, req.CheckOut, true); err != nil {
		return Booking{}, err
	}
	if len(req.Rooms) < 2 || len(req.Rooms) > MaxOnlineRooms {
		return Booking{}, invalid("Choose 2 to %d rooms. For more, please contact the hotel.", MaxOnlineRooms)
	}
	req.Rooms = append([]RoomWanted(nil), req.Rooms...)
	req.Request = strings.Join(strings.Fields(req.Request), " ")
	if len([]rune(req.Request)) > 300 {
		return Booking{}, invalid("Keep your request under 300 characters.")
	}
	if req.Arrival != "" {
		if _, err := time.Parse("15:04", req.Arrival); err != nil {
			return Booking{}, invalid("Choose about when you will arrive.")
		}
	}
	for i, r := range req.Rooms {
		req.Rooms[i].Guest = strings.Join(strings.Fields(r.Guest), " ")
		if len(r.Guest) > 120 {
			return Booking{}, invalid("The guest name for room %d is too long.", i+1)
		}
		if r.Adults < 1 || r.Adults > 20 || r.Children < 0 || r.Children > 20 {
			return Booking{}, invalid("Room %d needs 1 to 20 adults and 0 to 20 children.", i+1)
		}
	}
	if req.QuotedKobo == nil {
		return Booking{}, invalid("the total for the rooms is required")
	}
	part := func(i int) string { return fmt.Sprintf("%s/%d", req.RequestID, i+1) }
	var ref string
	err = h.write(ctx, func(tx *sql.Tx) error {
		again, err := sameRooms(tx, req, guest, part, &ref)
		if again || err != nil {
			return err // already handled: the same hold
		}
		now := h.now()
		if ref, err = newCode(tx, "GR-", "booking_groups"); err != nil {
			return err
		}
		guestID, err := insertGuest(tx, now, guest, GuestDetails{})
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO booking_groups (ref, name, contact_name, contact_phone, contact_email, notes, guest_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, ref, guest.Name, guest.Name, guest.Phone, guest.Email, req.note(), guestID, ts(now), ts(now))
		if err != nil {
			return err
		}
		groupID, _ := res.LastInsertId()
		if err := logChange(tx, now, "booking_groups", groupID); err != nil {
			return err
		}
		var grand int64
		for i, r := range req.Rooms {
			var name string
			var sell bool
			var capacity int
			err := tx.QueryRow(`SELECT name, sell_online, capacity FROM room_types WHERE id = ?`, r.RoomTypeID).Scan(&name, &sell, &capacity)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && !sell) {
				return invalid("Room %d cannot be booked online. Choose another kind of room.", i+1)
			}
			if err != nil {
				return err
			}
			if r.Adults+r.Children > capacity {
				return invalid("Room %d (%s) sleeps up to %d guests. Choose a larger room or move a guest to another room.", i+1, name, capacity)
			}
			_, total, err := priceStay(tx, r.RoomTypeID, req.CheckIn, req.CheckOut)
			if err != nil {
				return err
			}
			_, tax, err := computeTaxes(tx, req.CheckIn, total, 0, 0, 0)
			if err != nil {
				return err
			}
			grand += total + tax
			// The rooms already held in this step are taken for the next one.
			roomID, err := freeRoomOfType(tx, r.RoomTypeID, req.CheckIn, req.CheckOut, ts(now), 0)
			if errors.Is(err, sql.ErrNoRows) {
				return &Error{ErrSoldOut.Code, "There aren't enough free rooms of the kind " + name + " for those dates. No room was booked. Choose another kind of room or other dates."}
			}
			if err != nil {
				return err
			}
			staying := guestID
			if r.Guest != "" && r.Guest != guest.Name {
				if staying, err = insertGuest(tx, now, Guest{Name: r.Guest, Phone: guest.Phone, Email: guest.Email}, GuestDetails{}); err != nil {
					return err
				}
			}
			one, err := newRef(tx)
			if err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO bookings (ref, room_id, guest_id, check_in, check_out, status, source,
				hold_expires_at, total_kobo, request_id, adults, children, group_id, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, 'hold', 'online', ?, ?, ?, ?, ?, ?, ?, ?)`, one, roomID, staying, req.CheckIn, req.CheckOut,
				ts(now.Add(ttl)), total, part(i), r.Adults, r.Children, groupID, ts(now), ts(now))
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			if err := logChange(tx, now, "bookings", id); err != nil {
				return err
			}
		}
		if *req.QuotedKobo != grand {
			return &Error{Code: "conflict", Msg: "The price has changed. Review the new total before booking."}
		}
		return nil
	})
	if err != nil {
		return Booking{}, err
	}
	return h.Stay(ctx, ref)
}

// sameRooms finds the rooms an earlier try of this request held, and refuses
// a request number that was used for something else.
func sameRooms(tx *sql.Tx, req HoldRoomsRequest, guest Guest, part func(int) string, ref *string) (bool, error) {
	var groupID int64
	err := tx.QueryRow(`SELECT g.id, g.ref FROM bookings b JOIN booking_groups g ON g.id = b.group_id WHERE b.request_id = ?`, part(0)).Scan(&groupID, ref)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var held int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM bookings WHERE group_id = ? AND source = 'online'`, groupID).Scan(&held); err != nil {
		return false, err
	}
	same := held == len(req.Rooms)
	for i, r := range req.Rooms {
		var ok bool
		name := guest.Name
		if r.Guest != "" {
			name = r.Guest
		}
		err := tx.QueryRow(`SELECT b.group_id = ? AND r.room_type_id = ? AND b.check_in = ? AND b.check_out = ? AND b.adults = ? AND b.children = ?
			AND g.name = ? AND g.phone = ? AND g.email = ? FROM bookings b JOIN rooms r ON r.id = b.room_id JOIN guests g ON g.id = b.guest_id
			WHERE b.request_id = ?`, groupID, r.RoomTypeID, req.CheckIn, req.CheckOut, r.Adults, r.Children, name, guest.Phone, guest.Email, part(i)).Scan(&ok)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		same = same && ok
	}
	if !same {
		return false, &Error{Code: "conflict", Msg: "This request was used for a different stay. Check the original booking before trying again."}
	}
	return true, nil
}

// heldRoom is a room of a group, as confirming and releasing need it.
type heldRoom struct {
	id, roomID, typeID          int64
	ref, status, reason, in, to string
}

func heldRooms(tx *sql.Tx, ref string) (int64, []heldRoom, error) {
	var groupID int64
	err := tx.QueryRow(`SELECT id FROM booking_groups WHERE ref = ?`, ref).Scan(&groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	rows, err := tx.Query(`SELECT b.id, b.room_id, r.room_type_id, b.ref, b.status, b.cancel_reason, b.check_in, b.check_out
		FROM bookings b JOIN rooms r ON r.id = b.room_id WHERE b.group_id = ? AND b.source = 'online' ORDER BY b.id`, groupID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var out []heldRoom
	for rows.Next() {
		var m heldRoom
		if err := rows.Scan(&m.id, &m.roomID, &m.typeID, &m.ref, &m.status, &m.reason, &m.in, &m.to); err != nil {
			return 0, nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	if len(out) == 0 {
		return 0, nil, ErrNotFound // a group made at the desk was never held
	}
	return groupID, out, nil
}

var errRoomGone = errors.New("a room of the group is gone")

// confirmRooms is ConfirmBy for rooms booked together: all are confirmed and
// the payment is on their bills, or none is and the payment is owed back.
func (h *Hotel) confirmRooms(ctx context.Context, ref, paymentRef string, paidKobo int64, by Actor) (Booking, error) {
	lost := false
	err := h.write(ctx, func(tx *sql.Tx) error {
		groupID, rooms, err := heldRooms(tx, ref)
		if err != nil {
			return err
		}
		now := h.now()
		recorded := false
		if paidKobo > 0 {
			err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
				WHERE b.group_id = ? AND l.kind = 'payment' AND l.reference = ? AND l.voided = 0)`, groupID, paymentRef).Scan(&recorded)
			if err != nil {
				return err
			}
		}
		pay := func() error {
			if paidKobo <= 0 || recorded {
				return nil
			}
			return h.shareGroup(tx, groupID, paidKobo, FolioLine{Kind: "payment", Description: "Online payment", Method: "paystack", Reference: paymentRef}, by, addLine)
		}
		waiting, booked := true, false
		for _, r := range rooms {
			switch {
			case r.status == "confirmed" || r.status == "checked_in" || r.status == "checked_out":
				booked, waiting = true, false
			case r.status == "hold", r.status == "cancelled" && r.reason == "hold_expired":
			default:
				waiting = false
			}
		}
		if booked {
			return pay() // already confirmed: confirming twice is harmless
		}
		if !waiting && paidKobo <= 0 {
			return ErrNotHeld
		}
		if waiting {
			if _, err := tx.Exec(`SAVEPOINT rooms`); err != nil {
				return err
			}
			for _, r := range rooms {
				if err = h.keepRoom(tx, now, r, paymentRef); err != nil {
					break
				}
			}
			if err == nil {
				if _, err := tx.Exec(`RELEASE rooms`); err != nil {
					return err
				}
				if err := pay(); err != nil {
					return err
				}
				return h.notifyOnlineRooms(tx, now, groupID)
			}
			if !errors.Is(err, errRoomGone) {
				return err
			}
			if _, err := tx.Exec(`ROLLBACK TO rooms`); err != nil {
				return err
			}
			if _, err := tx.Exec(`RELEASE rooms`); err != nil {
				return err
			}
		}
		// Not every room could be kept, so none is. A payment goes on the first
		// room's bill, where it shows as money the hotel owes the guest.
		lost = true
		for _, r := range rooms {
			if r.status != "hold" && r.reason != "hold_expired" {
				continue
			}
			if _, err := tx.Exec(`UPDATE bookings SET status = 'cancelled', cancel_reason = 'paid_after_expiry', payment_ref = ?,
				hold_expires_at = NULL, updated_at = ? WHERE id = ?`, paymentRef, ts(now), r.id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", r.id); err != nil {
				return err
			}
		}
		if paidKobo > 0 && !recorded {
			return recordOnlinePayment(tx, now, rooms[0].id, paidKobo, paymentRef, by)
		}
		return nil
	})
	if err != nil {
		return Booking{}, err
	}
	b, err := h.Stay(ctx, ref)
	if err == nil && lost {
		err = ErrHoldLost
	}
	return b, err
}

// keepRoom confirms one held room, moving it to another of the same type if
// its own was taken after the hold ran out.
func (h *Hotel) keepRoom(tx *sql.Tx, now time.Time, r heldRoom, paymentRef string) error {
	free, err := roomFree(tx, r.roomID, r.in, r.to, ts(now), r.id, true)
	if err != nil {
		return err
	}
	if !free {
		r.roomID, err = freeRoomOfType(tx, r.typeID, r.in, r.to, ts(now), r.id)
		if errors.Is(err, sql.ErrNoRows) {
			return errRoomGone
		}
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE bookings SET status = 'confirmed', room_id = ?, hold_expires_at = NULL, payment_ref = ?,
		cancel_reason = '', updated_at = ? WHERE id = ?`, r.roomID, paymentRef, ts(now), r.id); err != nil {
		return err
	}
	return logChange(tx, now, "bookings", r.id)
}

// releaseRooms is Release for rooms booked together.
func (h *Hotel) releaseRooms(ctx context.Context, ref string) (Booking, error) {
	err := h.write(ctx, func(tx *sql.Tx) error {
		_, rooms, err := heldRooms(tx, ref)
		if err != nil {
			return err
		}
		now, n := h.now(), 0
		for _, r := range rooms {
			if r.status != "hold" {
				continue
			}
			n++
			if _, err := tx.Exec(`UPDATE bookings SET status = 'cancelled', cancel_reason = 'released', hold_expires_at = NULL,
				updated_at = ? WHERE id = ?`, ts(now), r.id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", r.id); err != nil {
				return err
			}
		}
		if n == 0 {
			return &Error{"bad_state", "these rooms are not on hold"}
		}
		return nil
	})
	if err != nil {
		return Booking{}, err
	}
	return h.Stay(ctx, ref)
}

// Stay is a guest's online booking by its code: one room (BK-…), or several
// booked together (GR-…) as one booking with the rooms' totals added up. A
// group made at the front desk isn't a guest's own booking, so it isn't found.
func (h *Hotel) Stay(ctx context.Context, ref string) (Booking, error) {
	f, err := h.stayFolio(ctx, ref, false)
	return f.Booking, err
}

// StayFolio is the bill for a Stay. A payment shared out over the rooms is one
// line again, as the guest made it.
func (h *Hotel) StayFolio(ctx context.Context, ref string) (Folio, error) {
	return h.stayFolio(ctx, ref, true)
}

func (h *Hotel) stayFolio(ctx context.Context, ref string, lines bool) (Folio, error) {
	if !isGroupRef(ref) {
		if lines {
			return h.Folio(ctx, ref)
		}
		b, err := h.GetBooking(ctx, ref)
		return Folio{Booking: b}, err
	}
	var groupID int64
	err := h.db.QueryRowContext(ctx, `SELECT g.id FROM booking_groups g WHERE g.ref = ?
		AND EXISTS (SELECT 1 FROM bookings b WHERE b.group_id = g.id AND b.source = 'online')`, ref).Scan(&groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return Folio{}, ErrNotFound
	}
	if err != nil {
		return Folio{}, err
	}
	g, err := h.GroupBill(ctx, groupID)
	if err != nil || len(g.Rooms) == 0 {
		return Folio{}, err
	}
	out := Folio{RoomKobo: g.RoomKobo, ChargesKobo: g.ChargesKobo, DiscountsKobo: g.DiscountsKobo, PaymentsKobo: g.PaymentsKobo,
		RefundsKobo: g.RefundsKobo, CompanyKobo: g.CompanyKobo, TaxKobo: g.TaxKobo, BalanceKobo: g.BalanceKobo, Lines: []FolioLine{}}
	out.Booking = addUp(g)
	if !lines {
		return out, nil
	}
	at := map[string]int{}
	for _, r := range g.Rooms {
		f, err := h.Folio(ctx, r.Booking.Ref)
		if err != nil {
			return out, err
		}
		out.Companies = append(out.Companies, f.Companies...)
		for _, l := range f.Lines {
			key := l.Kind + "|" + l.Method + "|" + l.Reference + "|" + l.CreatedAt
			if i, ok := at[key]; ok && (l.Kind == "payment" || l.Kind == "refund") && !l.Voided && !out.Lines[i].Voided {
				out.Lines[i].AmountKobo += l.AmountKobo
				continue
			}
			at[key] = len(out.Lines)
			out.Lines = append(out.Lines, l)
		}
	}
	return out, nil
}

// addUp makes one booking of a group's rooms. Rooms that were cancelled count
// only when all were.
func addUp(g GroupBill) Booking {
	b := Booking{Ref: g.Group.Ref, GroupID: g.Group.ID, GroupName: g.Group.Name, Source: "online", CreatedAt: g.Group.CreatedAt,
		Guest: Guest{Name: g.Group.ContactName, Phone: g.Group.ContactPhone, Email: g.Group.ContactEmail}}
	gone := func(r GroupRoomBill) bool { return r.Booking.Status == "cancelled" || r.Booking.Status == "no_show" }
	all := true
	for _, r := range g.Rooms {
		all = all && gone(r)
	}
	rank := map[string]int{"cancelled": 0, "no_show": 1, "checked_out": 2, "hold": 3, "confirmed": 4, "checked_in": 5}
	kinds, count, numbers := []string{}, map[string]int{}, []string{}
	for _, r := range g.Rooms {
		x := r.Booking
		if gone(r) && !all {
			continue
		}
		b.Rooms = append(b.Rooms, x)
		if b.Status == "" || rank[x.Status] > rank[b.Status] {
			b.Status, b.CancelReason, b.HoldExpiresAt, b.PaymentRef = x.Status, x.CancelReason, x.HoldExpiresAt, x.PaymentRef
		}
		if b.CheckIn == "" || x.CheckIn < b.CheckIn {
			b.CheckIn = x.CheckIn
		}
		b.CheckOut = max(b.CheckOut, x.CheckOut)
		b.TotalKobo += x.TotalKobo
		b.CancelFeeKobo += x.CancelFeeKobo
		b.TaxKobo += r.TaxKobo
		b.GrandTotalKobo += r.RoomKobo + r.TaxKobo
		if count[x.RoomType]++; count[x.RoomType] == 1 {
			kinds = append(kinds, x.RoomType)
		}
		numbers = append(numbers, x.RoomNumber)
	}
	for i, k := range kinds {
		kinds[i] = fmt.Sprintf("%d x %s", count[k], k) // a plain x: an SMS can't carry ×
	}
	b.RoomType, b.RoomNumber = strings.Join(kinds, ", "), strings.Join(numbers, ", ")
	return b
}

// StayCancelQuote is CancelQuote for a Stay.
func (h *Hotel) StayCancelQuote(ctx context.Context, ref string) (CancelQuote, error) {
	if !isGroupRef(ref) {
		return h.CancelQuote(ctx, ref)
	}
	b, err := h.Stay(ctx, ref)
	if err != nil {
		return CancelQuote{}, err
	}
	var sum CancelQuote
	for i, r := range b.Rooms {
		q, err := h.CancelQuote(ctx, r.Ref)
		if err != nil {
			return sum, err
		}
		if i == 0 {
			sum = q
			continue
		}
		sum.Free = sum.Free && q.Free
		sum.KeptKobo += q.KeptKobo
		sum.PaidKobo += q.PaidKobo
		sum.RefundKobo += q.RefundKobo
	}
	return sum, nil
}

// StayRef is the code a guest knows a room by: the group's for rooms booked
// online together, otherwise its own.
func (h *Hotel) StayRef(ctx context.Context, ref string) string {
	var group string
	if h.db.QueryRowContext(ctx, `SELECT g.ref FROM bookings b JOIN booking_groups g ON g.id = b.group_id
		WHERE b.ref = ? AND b.source = 'online'`, ref).Scan(&group) == nil {
		return group
	}
	return ref
}

// notifyOnlineRooms is notifyOnlineBooking, once for all the rooms.
func (h *Hotel) notifyOnlineRooms(tx *sql.Tx, now time.Time, groupID int64) error {
	var ref, guest, in, out, payRef, rooms, note string
	var total int64
	var n int
	if err := tx.QueryRow(`SELECT g.ref, g.contact_name, g.notes, MIN(b.check_in), MAX(b.check_out), MAX(b.payment_ref), GROUP_CONCAT(r.number, ', '),
		SUM(b.total_kobo), COUNT(*) FROM booking_groups g JOIN bookings b ON b.group_id = g.id JOIN rooms r ON r.id = b.room_id
		WHERE g.id = ? AND b.status = 'confirmed'`, groupID).Scan(&ref, &guest, &note, &in, &out, &payRef, &rooms, &total, &n); err != nil {
		return err
	}
	paid := "paid online"
	if payRef == "" || payRef == "pay_at_hotel" {
		paid = "to pay at the hotel"
	}
	body := fmt.Sprintf("%s · %d rooms (%s) · %s to %s · %s, %s", guest, n, rooms, noteDate(in), noteDate(out), nairaText(total), paid)
	if extra := strings.TrimSpace(strings.TrimPrefix(note, "Booked online.")); extra != "" {
		body += " · " + extra
	}
	return h.notify(tx, now, NoteOnlineBooking, "New online booking", body, "#/group/"+itoa(groupID), "online:"+ref)
}
