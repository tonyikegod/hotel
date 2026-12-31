package hotel

// Group and multi-room bookings (BACKLOG T11): several rooms booked in one
// step for one party, with one contact and one combined bill.
//
// Each room is still an ordinary booking with its own bill lines, so check-in,
// moving rooms, reports, invoices and the change log all work as before. The
// group adds:
//   - booking all its rooms in one transaction: if any room is taken, none
//     is booked (rule 3);
//   - a combined bill: the rooms' bills added up;
//   - one payment for the whole group, shared out over the rooms that owe;
//   - checking every room in, or out, in one step.
// Each of these records one event for the owner's alerts, not one per room.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MaxGroupRooms is the most rooms one group booking can take in one step.
const MaxGroupRooms = 60

// Group is a party of bookings.
type Group struct {
	ID           int64  `json:"id"`
	Ref          string `json:"ref"`
	Name         string `json:"name"`
	Company      string `json:"company"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	ContactEmail string `json:"contact_email"`
	Notes        string `json:"notes"`
	CreatedAt    string `json:"created_at"`
}

// GroupRoom is one room of a new group booking.
type GroupRoom struct {
	RoomID int64 `json:"room_id"`
	// RateKobo per night; 0 means the price list.
	RateKobo int64 `json:"rate_kobo"`
	// Guest staying in the room. With no name, the room is booked under the
	// group's contact. A guest with a name but no phone or email is reached
	// through the contact.
	Guest Guest `json:"guest"`
}

// GroupBooking books several rooms for the same dates in one step.
type GroupBooking struct {
	Name     string      `json:"name"`
	Company  string      `json:"company"`
	Contact  Guest       `json:"contact"`
	Notes    string      `json:"notes"`
	CheckIn  string      `json:"check_in"`
	CheckOut string      `json:"check_out"`
	Rooms    []GroupRoom `json:"rooms"`
	// Optional payment taken now, shared out over the rooms.
	DepositKobo   int64  `json:"deposit_kobo"`
	DepositMethod string `json:"deposit_method"`
	By            Actor  `json:"-"`
}

// GroupRoomBill is one room's part of the group bill.
type GroupRoomBill struct {
	Booking       Booking `json:"booking"`
	RoomKobo      int64   `json:"room_kobo"`
	ChargesKobo   int64   `json:"charges_kobo"`
	DiscountsKobo int64   `json:"discounts_kobo"`
	TaxKobo       int64   `json:"tax_kobo"`
	PaymentsKobo  int64   `json:"payments_kobo"`
	RefundsKobo   int64   `json:"refunds_kobo"`
	CompanyKobo   int64   `json:"company_kobo"` // taken over by a company (T222)
	BalanceKobo   int64   `json:"balance_kobo"`
}

// GroupBill is the group with all its rooms and their bills added up.
// BalanceKobo > 0: the group owes the hotel. < 0: the hotel owes the group.
type GroupBill struct {
	Group         Group           `json:"group"`
	Rooms         []GroupRoomBill `json:"rooms"`
	CheckIn       string          `json:"check_in"`
	CheckOut      string          `json:"check_out"`
	RoomKobo      int64           `json:"room_kobo"`
	ChargesKobo   int64           `json:"charges_kobo"`
	DiscountsKobo int64           `json:"discounts_kobo"`
	TaxKobo       int64           `json:"tax_kobo"`
	PaymentsKobo  int64           `json:"payments_kobo"`
	RefundsKobo   int64           `json:"refunds_kobo"`
	CompanyKobo   int64           `json:"company_kobo"`
	BalanceKobo   int64           `json:"balance_kobo"`
	Statuses      map[string]int  `json:"statuses"`
}

// GroupSummary is a line in the list of groups.
type GroupSummary struct {
	Group
	Rooms    int    `json:"rooms"`
	Active   int    `json:"active"` // rooms confirmed or checked in
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
}

func cleanGroup(g Group) (Group, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.Company = strings.TrimSpace(g.Company)
	g.ContactName = strings.TrimSpace(g.ContactName)
	g.ContactPhone = strings.TrimSpace(g.ContactPhone)
	g.ContactEmail = strings.TrimSpace(g.ContactEmail)
	g.Notes = strings.TrimSpace(g.Notes)
	switch {
	case g.Name == "":
		return g, invalid("give the group a name, for example \"Okafor wedding\" or the company")
	case len(g.Name) > 120 || len(g.Company) > 120 || len(g.ContactName) > 120:
		return g, invalid("the group's name, company or contact is too long")
	case len(g.ContactPhone) > 40 || len(g.ContactEmail) > 160:
		return g, invalid("the contact's phone or email is too long")
	case len(g.Notes) > 1000:
		return g, invalid("keep the notes under 1,000 characters")
	}
	return g, nil
}

// CreateGroupBooking books every room or none.
func (h *Hotel) CreateGroupBooking(ctx context.Context, gb GroupBooking) (GroupBill, error) {
	contact, err := validGuest(gb.Contact)
	if err != nil {
		return GroupBill{}, invalid("the group's contact: %s", err.Error())
	}
	g, err := cleanGroup(Group{Name: gb.Name, Company: gb.Company, ContactName: contact.Name,
		ContactPhone: contact.Phone, ContactEmail: contact.Email, Notes: gb.Notes})
	if err != nil {
		return GroupBill{}, err
	}
	nights, err := h.stay(gb.CheckIn, gb.CheckOut, false)
	if err != nil {
		return GroupBill{}, err
	}
	switch {
	case len(gb.Rooms) == 0:
		return GroupBill{}, invalid("choose the rooms for the group")
	case len(gb.Rooms) > MaxGroupRooms:
		return GroupBill{}, invalid("a group can book up to %d rooms at once", MaxGroupRooms)
	case gb.DepositKobo < 0 || (gb.DepositKobo > 0 && !validMethod(gb.DepositMethod)):
		return GroupBill{}, invalid("deposit needs a payment method: cash, pos, transfer or other")
	}
	seen := map[int64]bool{}
	guests := make([]Guest, len(gb.Rooms))
	for i, r := range gb.Rooms {
		if seen[r.RoomID] {
			return GroupBill{}, invalid("a room is chosen twice")
		}
		seen[r.RoomID] = true
		if r.RateKobo < 0 {
			return GroupBill{}, invalid("rate cannot be negative")
		}
		if strings.TrimSpace(r.Guest.Name) == "" {
			continue // booked under the contact
		}
		gr := r.Guest
		if strings.TrimSpace(gr.Phone) == "" && strings.TrimSpace(gr.Email) == "" {
			gr.Phone, gr.Email = contact.Phone, contact.Email
		}
		if guests[i], err = validGuest(gr); err != nil {
			return GroupBill{}, err
		}
	}

	var groupID int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		ref, err := newCode(tx, "GR-", "booking_groups")
		if err != nil {
			return err
		}
		contactID, err := insertGuest(tx, now, contact, GuestDetails{Company: g.Company})
		if err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO booking_groups (ref, name, company, contact_name, contact_phone, contact_email,
			notes, guest_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ref, g.Name, g.Company, g.ContactName, g.ContactPhone, g.ContactEmail, g.Notes, contactID, ts(now), ts(now))
		if err != nil {
			return err
		}
		groupID, _ = res.LastInsertId()
		if err := logChange(tx, now, "booking_groups", groupID); err != nil {
			return err
		}
		var numbers []string
		var total int64
		for i, r := range gb.Rooms {
			d := DeskBooking{RoomID: r.RoomID, CheckIn: gb.CheckIn, CheckOut: gb.CheckOut, RateKobo: r.RateKobo,
				GroupID: groupID, By: gb.By}
			guest := guests[i]
			if guest.Name == "" {
				d.GuestID = contactID // Guest stays empty: the contact is not updated
			}
			id, _, err := h.bookRoom(tx, now, d, guest, Registration{StayDetails: StayDetails{Adults: 1}}, nights, false)
			if err != nil {
				return err // the whole group is rolled back
			}
			var number string
			var kobo int64
			if err := tx.QueryRow(`SELECT r.number, b.total_kobo FROM bookings b JOIN rooms r ON r.id = b.room_id
				WHERE b.id = ?`, id).Scan(&number, &kobo); err != nil {
				return err
			}
			numbers = append(numbers, number)
			total += kobo
		}
		details := fmt.Sprintf("Group %s: %d %s (%s), %s to %s, %s", g.Name, len(numbers), plural(len(numbers), "room", "rooms"),
			strings.Join(numbers, ", "), gb.CheckIn, gb.CheckOut, nairaText(total))
		if gb.DepositKobo > 0 {
			details += ". Deposit " + nairaText(gb.DepositKobo) + " by " + gb.DepositMethod
		}
		if err := h.event(tx, now, EventDeskBooking, ref, details); err != nil {
			return err
		}
		if gb.DepositKobo > 0 {
			return h.payGroup(tx, groupID, gb.DepositKobo, gb.DepositMethod, "", "Deposit", gb.By)
		}
		return nil
	})
	if err != nil {
		return GroupBill{}, err
	}
	return h.GroupBill(ctx, groupID)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// One more room for an existing group is a desk booking with GroupID set
// (CreateDeskBooking), so it may have dates of its own. With no guest name,
// it is booked under the group's contact.

// UpdateGroup changes a group's name, company, contact and notes.
func (h *Hotel) UpdateGroup(ctx context.Context, id int64, g Group) (GroupBill, error) {
	g, err := cleanGroup(g)
	if err != nil {
		return GroupBill{}, err
	}
	err = h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`UPDATE booking_groups SET name = ?, company = ?, contact_name = ?, contact_phone = ?,
			contact_email = ?, notes = ?, updated_at = ? WHERE id = ?`,
			g.Name, g.Company, g.ContactName, g.ContactPhone, g.ContactEmail, g.Notes, ts(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "booking_groups", id)
	})
	if err != nil {
		return GroupBill{}, err
	}
	return h.GroupBill(ctx, id)
}

func scanGroup(s interface{ Scan(...any) error }, g *Group) error {
	return s.Scan(&g.ID, &g.Ref, &g.Name, &g.Company, &g.ContactName, &g.ContactPhone, &g.ContactEmail, &g.Notes, &g.CreatedAt)
}

const groupColumns = `id, ref, name, company, contact_name, contact_phone, contact_email, notes, created_at`

// GroupBill is the group's combined bill, room by room.
func (h *Hotel) GroupBill(ctx context.Context, id int64) (GroupBill, error) {
	return groupBill(ctx, h.db, id)
}

func groupBill(ctx context.Context, q interface {
	queryer
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, id int64) (GroupBill, error) {
	var gb GroupBill
	err := scanGroup(q.QueryRow(`SELECT `+groupColumns+` FROM booking_groups WHERE id = ?`, id), &gb.Group)
	if errors.Is(err, sql.ErrNoRows) {
		return gb, ErrNotFound
	}
	if err != nil {
		return gb, err
	}
	rows, err := q.QueryContext(ctx, bookingSelect+` WHERE b.group_id = ? ORDER BY r.number, b.id`, id)
	if err != nil {
		return gb, err
	}
	var bookings []Booking
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			rows.Close()
			return gb, err
		}
		bookings = append(bookings, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return gb, err
	}
	gb.Rooms, gb.Statuses = []GroupRoomBill{}, map[string]int{}
	for _, b := range bookings {
		f, err := folioTotals(q, b.ID, b.Status)
		if err != nil {
			return gb, err
		}
		r := GroupRoomBill{Booking: b, RoomKobo: f.RoomKobo, ChargesKobo: f.ChargesKobo, DiscountsKobo: f.DiscountsKobo,
			TaxKobo: f.TaxKobo, PaymentsKobo: f.PaymentsKobo, RefundsKobo: f.RefundsKobo, CompanyKobo: f.CompanyKobo, BalanceKobo: f.BalanceKobo}
		gb.Rooms = append(gb.Rooms, r)
		gb.RoomKobo += r.RoomKobo
		gb.ChargesKobo += r.ChargesKobo
		gb.DiscountsKobo += r.DiscountsKobo
		gb.TaxKobo += r.TaxKobo
		gb.PaymentsKobo += r.PaymentsKobo
		gb.RefundsKobo += r.RefundsKobo
		gb.CompanyKobo += r.CompanyKobo
		gb.BalanceKobo += r.BalanceKobo
		gb.Statuses[b.Status]++
		if b.Status == "cancelled" || b.Status == "no_show" {
			continue
		}
		if gb.CheckIn == "" || b.CheckIn < gb.CheckIn {
			gb.CheckIn = b.CheckIn
		}
		if b.CheckOut > gb.CheckOut {
			gb.CheckOut = b.CheckOut
		}
	}
	return gb, nil
}

const groupListCols = `SELECT g.id, g.ref, g.name, g.company, g.contact_name, g.contact_phone,
		g.contact_email, g.notes, g.created_at, COUNT(b.id),
		COALESCE(SUM(b.status IN ('confirmed', 'checked_in')), 0),
		COALESCE(MIN(CASE WHEN b.status NOT IN ('cancelled', 'no_show') THEN b.check_in END), ''),
		COALESCE(MAX(CASE WHEN b.status NOT IN ('cancelled', 'no_show') THEN b.check_out END), '')
		FROM booking_groups g LEFT JOIN bookings b ON b.group_id = g.id`

// groupWhere limits a group list to those with a room still confirmed or
// checked in. Rooms a guest held online but never booked are no group (T160).
const groupWhere = `NOT EXISTS (SELECT 1 FROM bookings a WHERE a.group_id = g.id GROUP BY a.group_id
	HAVING MIN(a.status = 'hold' OR (a.status = 'cancelled' AND a.cancel_reason IN ('hold_expired', 'released'))) = 1)
	AND (? = 0 OR EXISTS (SELECT 1 FROM bookings a WHERE a.group_id = g.id AND a.status IN ('confirmed', 'checked_in')))`

func scanGroupSummary(rows *sql.Rows) (s GroupSummary, err error) {
	err = rows.Scan(&s.ID, &s.Ref, &s.Name, &s.Company, &s.ContactName, &s.ContactPhone, &s.ContactEmail,
		&s.Notes, &s.CreatedAt, &s.Rooms, &s.Active, &s.CheckIn, &s.CheckOut)
	return s, err
}

// ListGroups lists groups, newest first: only those with a room still
// confirmed or checked in when current is set.
func (h *Hotel) ListGroups(ctx context.Context, current bool) ([]GroupSummary, error) {
	rows, err := h.db.QueryContext(ctx, groupListCols+` WHERE `+groupWhere+` GROUP BY g.id ORDER BY g.id DESC LIMIT 200`, current)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupSummary{}
	for rows.Next() {
		s, err := scanGroupSummary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GroupsPage is ListGroups a page at a time, with no cap (T105).
func (h *Hotel) GroupsPage(ctx context.Context, current bool, page, size int) (Paged[GroupSummary], error) {
	ids, err := onePage(ctx, h.db, `SELECT g.id`, `FROM booking_groups g`, groupWhere, `g.id DESC`, []any{current}, page, size,
		func(rows *sql.Rows) (id int64, err error) { return id, rows.Scan(&id) })
	out := Paged[GroupSummary]{Items: []GroupSummary{}, Total: ids.Total, Page: ids.Page, Size: ids.Size}
	if err != nil || len(ids.Items) == 0 {
		return out, err
	}
	rows, err := h.db.QueryContext(ctx, groupListCols+` WHERE g.id IN (`+idList(ids.Items)+`) GROUP BY g.id ORDER BY g.id DESC`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		s, err := scanGroupSummary(rows)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, s)
	}
	return out, rows.Err()
}

// groupMember is a booking of a group, as the group actions need it.
type groupMember struct {
	id, roomID   int64
	ref, status  string
	number, hk   string
	checkInDate  string
	checkOutDate string
}

// groupNotReady lists the group's rooms due now that aren't clean yet.
func groupNotReady(members []groupMember, today string) error {
	var list []string
	for _, m := range members {
		if m.status == "confirmed" && m.checkInDate <= today && notReady(m.hk) {
			list = append(list, m.number)
		}
	}
	if len(list) == 0 {
		return nil
	}
	return &Error{"room_not_ready", plural(len(list), "room", "rooms") + " " + strings.Join(list, ", ") + " " +
		plural(len(list), "is", "are") + " not clean yet. Change " + plural(len(list), "that room", "those rooms") +
		", check in the rooms that are ready and let the others wait, or ask a manager"}
}

func groupMembers(tx *sql.Tx, groupID int64) (Group, []groupMember, error) {
	var g Group
	err := scanGroup(tx.QueryRow(`SELECT `+groupColumns+` FROM booking_groups WHERE id = ?`, groupID), &g)
	if errors.Is(err, sql.ErrNoRows) {
		return g, nil, ErrNotFound
	}
	if err != nil {
		return g, nil, err
	}
	rows, err := tx.Query(`SELECT b.id, b.room_id, b.ref, b.status, r.number, r.hk_status, b.check_in, b.check_out FROM bookings b
		JOIN rooms r ON r.id = b.room_id WHERE b.group_id = ? ORDER BY r.number, b.id`, groupID)
	if err != nil {
		return g, nil, err
	}
	defer rows.Close()
	var out []groupMember
	for rows.Next() {
		var m groupMember
		if err := rows.Scan(&m.id, &m.roomID, &m.ref, &m.status, &m.number, &m.hk, &m.checkInDate, &m.checkOutDate); err != nil {
			return g, nil, err
		}
		out = append(out, m)
	}
	return g, out, rows.Err()
}

// PayGroup takes one payment for the whole group. It is shared out over the
// rooms that owe, in room order; anything over what the group owes stays as
// credit on the first room still staying. A payment with a reference is
// recorded only once, however often it is sent.
func (h *Hotel) PayGroup(ctx context.Context, groupID, amount int64, method, reference string, by Actor) (GroupBill, error) {
	reference = strings.TrimSpace(reference)
	switch {
	case !validMethod(method):
		return GroupBill{}, invalid("payment method must be cash, pos, transfer, paystack or other")
	case amount <= 0:
		return GroupBill{}, invalid("amount must be more than zero")
	case len(reference) > 100:
		return GroupBill{}, invalid("the reference is too long")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		g, _, err := groupMembers(tx, groupID)
		if err != nil {
			return err
		}
		if reference != "" {
			var one int
			err := tx.QueryRow(`SELECT 1 FROM folio_lines l JOIN bookings b ON b.id = l.booking_id
				WHERE b.group_id = ? AND l.kind = 'payment' AND l.reference = ? AND l.voided = 0 LIMIT 1`, groupID, reference).Scan(&one)
			if err == nil {
				return nil // already recorded
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if err := h.payGroup(tx, groupID, amount, method, reference, "Group payment ("+method+")", by); err != nil {
			return err
		}
		return h.event(tx, h.now(), EventPayment, g.Ref, "Group "+g.Name+": "+nairaText(amount)+" by "+method+", taken by "+by.Name)
	})
	if err != nil {
		return GroupBill{}, err
	}
	return h.GroupBill(ctx, groupID)
}

// payGroup shares a payment out over the group's rooms (see PayGroup).
func (h *Hotel) payGroup(tx *sql.Tx, groupID, amount int64, method, reference, desc string, by Actor) error {
	return h.shareGroup(tx, groupID, amount, FolioLine{Kind: "payment", Description: desc, Method: method, Reference: reference}, by, h.insertLine)
}

// shareGroup is payGroup with how a line goes on a bill: staff can't add to a
// closed day, but money already paid online is always recorded.
func (h *Hotel) shareGroup(tx *sql.Tx, groupID, amount int64, l FolioLine, by Actor, add func(*sql.Tx, time.Time, int64, FolioLine, Actor) error) error {
	_, members, err := groupMembers(tx, groupID)
	if err != nil {
		return err
	}
	type owing struct {
		m       groupMember
		balance int64
	}
	var open []owing
	for _, m := range members {
		switch m.status {
		case "confirmed", "checked_in", "checked_out":
			f, err := folioTotals(tx, m.id, m.status)
			if err != nil {
				return err
			}
			open = append(open, owing{m, f.BalanceKobo})
		}
	}
	if len(open) == 0 {
		return invalid("this group has no rooms to pay for")
	}
	now := h.now()
	parts := map[int64]int64{}
	left := amount
	for _, o := range open {
		if left == 0 {
			break
		}
		if o.balance > 0 {
			part := min(o.balance, left)
			parts[o.m.id] += part
			left -= part
		}
	}
	if left > 0 { // more than the group owes: credit on the first room still staying
		credit := open[0].m.id
		for _, o := range open {
			if o.m.status != "checked_out" {
				credit = o.m.id
				break
			}
		}
		parts[credit] += left
	}
	for _, o := range open {
		if part := parts[o.m.id]; part > 0 {
			l.AmountKobo = part
			if err := add(tx, now, o.m.id, l, by); err != nil {
				return err
			}
		}
	}
	return nil
}

// GroupCheckIn says what to do with rooms of the group that aren't clean
// yet (T102). With neither, one such room stops the whole check-in.
type GroupCheckIn struct {
	// ReadyOnly checks in the rooms that are ready, and records that the
	// guests of the others have arrived and are waiting.
	ReadyOnly bool
	// Override lets guests into rooms still to be cleaned: a manager agreed.
	Override *RoomOverride
}

// CheckInGroup checks in every room of the group that is still to arrive,
// all or none. The registration details the hotel requires are checked for
// each room.
func (h *Hotel) CheckInGroup(ctx context.Context, groupID int64, how GroupCheckIn) (GroupBill, error) {
	required, err := h.RequiredRegistration(ctx)
	if err != nil {
		return GroupBill{}, err
	}
	var rooms []int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		g, members, err := groupMembers(tx, groupID)
		if err != nil {
			return err
		}
		now := h.now()
		var numbers []string
		until, today, later, waiting := "", h.Today(), 0, 0
		if !how.ReadyOnly && how.Override == nil { // name every room at once, not one per try
			if err := groupNotReady(members, today); err != nil {
				return err
			}
		}
		for _, m := range members {
			if m.status != "confirmed" {
				continue
			}
			if m.checkInDate > today { // a room the group takes from a later day (T64)
				later++
				continue
			}
			err := roomStillOccupied(tx, m.roomID, m.id)
			if err == nil {
				err = h.roomNotReady(tx, now, m.roomID, m.ref, how.Override)
			}
			if how.ReadyOnly {
				switch CodeOf(err) {
				case "room_occupied", "room_not_ready", "room_out_of_order":
					if err := setArrived(tx, now, m.id); err != nil {
						return err
					}
					waiting++
					continue
				}
			}
			if err != nil {
				return roomError(m.number, err)
			}
			reg, err := loadRegistration(tx, m.id)
			if err != nil {
				return err
			}
			if err := checkRegistration(reg, required); err != nil {
				return roomError(m.number, err)
			}
			if _, err := tx.Exec(`UPDATE bookings SET status = 'checked_in', checked_in_at = ?, hold_expires_at = NULL,
				updated_at = ? WHERE id = ?`, ts(now), ts(now), m.id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", m.id); err != nil {
				return err
			}
			numbers = append(numbers, m.number)
			rooms = append(rooms, m.roomID)
			until = max(until, m.checkOutDate)
		}
		if len(numbers) == 0 {
			if waiting > 0 {
				return nil // everyone is here, waiting for their rooms
			}
			if later > 0 {
				return &Error{"too_early", "this group's rooms start on a later day: check them in on their arrival date, or move the arrival to today first"}
			}
			return &Error{"bad_state", "no room in this group is waiting to check in"}
		}
		return h.event(tx, now, EventCheckIn, g.Ref, fmt.Sprintf("Group %s: %d %s (%s), until %s", g.Name, len(numbers),
			plural(len(numbers), "room", "rooms"), strings.Join(numbers, ", "), until))
	})
	if err != nil {
		return GroupBill{}, err
	}
	for _, r := range rooms {
		h.roomEvent(r, "check_in")
	}
	return h.GroupBill(ctx, groupID)
}

// CheckOutGroup checks out every room of the group that is checked in, in
// one step. While the rooms being checked out owe money, it refuses unless
// force is set (an admin's decision, as for one room). A room that owes is
// covered if another room of the group has paid enough: the group has one
// bill.
func (h *Hotel) CheckOutGroup(ctx context.Context, groupID int64, force bool) (GroupBill, error) {
	var rooms []int64
	err := h.write(ctx, func(tx *sql.Tx) error {
		g, members, err := groupMembers(tx, groupID)
		if err != nil {
			return err
		}
		var leaving []groupMember
		var balance int64
		for _, m := range members {
			if m.status != "checked_in" {
				continue
			}
			f, err := folioTotals(tx, m.id, m.status)
			if err != nil {
				return err
			}
			balance += f.BalanceKobo
			leaving = append(leaving, m)
		}
		if len(leaving) == 0 {
			return &Error{"bad_state", "no room in this group is checked in"}
		}
		if balance > 0 && !force {
			return &Error{"balance_due", "the group still owes " + nairaText(balance) + ". Take the payment first, then check out. Only an admin can check out a group that still owes"}
		}
		now := h.now()
		var numbers []string
		for _, m := range leaving {
			if _, err := tx.Exec(`UPDATE bookings SET status = 'checked_out', checked_out_at = ?, updated_at = ? WHERE id = ?`,
				ts(now), ts(now), m.id); err != nil {
				return err
			}
			if err := logChange(tx, now, "bookings", m.id); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE rooms SET hk_status = 'dirty', updated_at = ? WHERE id = ? AND hk_status != 'out_of_order'`,
				ts(now), m.roomID); err != nil {
				return err
			}
			if err := logChange(tx, now, "rooms", m.roomID); err != nil {
				return err
			}
			numbers = append(numbers, m.number)
			rooms = append(rooms, m.roomID)
		}
		details := fmt.Sprintf("Group %s: %d %s (%s)", g.Name, len(numbers), plural(len(numbers), "room", "rooms"), strings.Join(numbers, ", "))
		if balance > 0 {
			details += ". Left owing " + nairaText(balance)
		}
		return h.event(tx, now, EventCheckOut, g.Ref, details)
	})
	if err != nil {
		return GroupBill{}, err
	}
	for _, r := range rooms {
		h.roomEvent(r, "check_out")
	}
	return h.GroupBill(ctx, groupID)
}

// roomError puts the room number in front of a refusal about one room.
func roomError(number string, err error) error {
	var e *Error
	if errors.As(err, &e) {
		return &Error{e.Code, "Room " + number + ": " + e.Msg}
	}
	return err
}
