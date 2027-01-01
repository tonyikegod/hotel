package hotel

// In-app notifications for staff (BACKLOG T27).
//
// A notification is written in the same transaction as what caused it (a new
// online booking, a dish ready, a room cleaned...), for the roles that need
// it or for one person. The staff app asks for them every 15 seconds and
// shows a bell with the unread count. Each person marks their own as read,
// or removes them from their list.
//
// Notifications stay at the hotel PC (or, for hotels without one, the VPS):
// they are not replicated, and they are removed after 30 days. Guests
// overdue at check-out are found when staff ask for notifications, so
// nothing runs while nobody has the app open (rule 13).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Notification kinds.
const (
	NoteOnlineBooking = "online_booking"
	NoteLowStock      = "low_stock"
	NoteDelivered     = "dish_delivered"
	NoteDishReady     = "dish_ready"
	NoteRoomCleaned   = "room_cleaned"
	NoteGuestRoom     = "guest_room_ready" // a room a guest is due in today is clean (T102)
	NoteOverdue       = "checkout_overdue"
	NoteFault         = "fault"
	NoteFaultFixed    = "fault_fixed"
	NotePower         = "power"
	NoteCashShort     = "cash_short"
	NoteDoubleSale    = "double_sale" // a travel-site block overlaps our booking
	// For one person only.
	NoteRoomsGiven = "rooms_given"
	NoteSentBack   = "sent_back"
	NoteFaultJob   = "fault_job"
)

// NoteRoles says which roles receive each kind sent to roles.
var NoteRoles = map[string][]string{
	NoteOnlineBooking: {"admin", "frontdesk"},
	NoteLowStock:      {"admin", "store"},
	NoteDelivered:     {"frontdesk", "pos"},
	NoteDishReady:     {"frontdesk", "pos"},
	NoteRoomCleaned:   {"admin", "frontdesk"},
	NoteGuestRoom:     {"admin", "frontdesk"},
	NoteOverdue:       {"admin", "frontdesk"},
	NoteFault:         {"admin", "frontdesk"},
	NoteFaultFixed:    {"admin", "frontdesk"},
	NotePower:         {"admin", "frontdesk"},
	NoteCashShort:     {"admin"},
	NoteDoubleSale:    {"admin", "frontdesk"},
}

// Notification is one item in someone's list.
type Notification struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Link      string `json:"link"`
	CreatedAt string `json:"created_at"`
	Read      bool   `json:"read"`
}

// Notifications is what the bell shows.
type Notifications struct {
	Unread int            `json:"unread"`
	Items  []Notification `json:"items"`
}

const (
	noteShowDays = 7  // how far back the list goes
	noteKeepDays = 30 // removed after this
)

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") // never half a letter, or half of ₦
	}
	return s
}

// notify writes a notification for the roles of its kind, inside a write.
// once, if set, makes it a one-off: a second one with the same key is
// ignored.
func (h *Hotel) notify(tx *sql.Tx, now time.Time, kind, title, body, link, once string) error {
	roles, ok := NoteRoles[kind]
	if !ok {
		return fmt.Errorf("notification kind %q has no roles", kind)
	}
	var key any
	if once != "" {
		key = once
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO notifications (kind, roles, title, body, link, once_key, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, kind, ","+strings.Join(roles, ",")+",", clip(title, 120), clip(body, 400), link, key, ts(now))
	return err
}

// notifyStaff writes a notification for one person.
func (h *Hotel) notifyStaff(tx *sql.Tx, now time.Time, staffID int64, kind, title, body, link string) error {
	if staffID == 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO notifications (kind, staff_id, title, body, link, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		kind, staffID, clip(title, 120), clip(body, 400), link, ts(now))
	return err
}

// noteFromEvent turns events staff need to act on into notifications (called
// by event, in the same transaction).
func (h *Hotel) noteFromEvent(tx *sql.Tx, now time.Time, kind, subject, details string) error {
	switch kind {
	case EventLowStock:
		return h.notify(tx, now, NoteLowStock, "Low stock: "+subject, details, "#/stock", "")
	case EventPowerTamper:
		return h.notify(tx, now, NotePower, "Power on with no guest: "+subject, details, "#/power", "")
	case EventDeviceUnreachable:
		return h.notify(tx, now, NotePower, "Power device not answering: "+subject, details, "#/power", "")
	}
	return nil
}

// notifyOnlineBooking tells the desk about a confirmed online booking.
func (h *Hotel) notifyOnlineBooking(tx *sql.Tx, now time.Time, bookingID int64) error {
	var ref, guest, room, in, out, payRef string
	var total int64
	if err := tx.QueryRow(`SELECT b.ref, g.name, r.number, b.check_in, b.check_out, b.total_kobo, b.payment_ref FROM bookings b
		JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id WHERE b.id = ?`, bookingID).
		Scan(&ref, &guest, &room, &in, &out, &total, &payRef); err != nil {
		return err
	}
	paid := "paid online"
	if payRef == "" || payRef == "pay_at_hotel" {
		paid = "to pay at the hotel"
	}
	body := fmt.Sprintf("%s · Room %s · %s to %s · %s, %s", guest, room, noteDate(in), noteDate(out), nairaText(total), paid)
	return h.notify(tx, now, NoteOnlineBooking, "New online booking", body, "#/booking/"+ref, "online:"+ref)
}

// notifyDishReady tells the bar and desk a dish is ready to serve.
func (h *Hotel) notifyDishReady(tx *sql.Tx, now time.Time, lineID int64) error {
	var name, label, ref string
	var qty float64
	if err := tx.QueryRow(`SELECT l.name, l.qty, o.label, o.ref FROM order_lines l JOIN orders o ON o.id = l.order_id
		WHERE l.id = ?`, lineID).Scan(&name, &qty, &label, &ref); err != nil {
		return err
	}
	where := label
	if where == "" {
		where = "Order " + ref
	}
	return h.notify(tx, now, NoteDishReady, fmt.Sprintf("Ready: %s × %s", trimNum(qty), name), where, "#/pos",
		"dish:"+itoa(lineID))
}

func noteDate(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("Mon 2 Jan")
}

// CheckOverdueCheckouts tells the desk, once a day per guest, about guests
// still in after their check-out time. It also removes old notifications.
// It writes only when there is something new, so calling it often is cheap.
func (h *Hotel) CheckOverdueCheckouts(ctx context.Context) error {
	today := h.Today()
	due, err := h.listWhere(ctx, `b.status = 'checked_in' AND b.check_out <= ?`, today)
	if err != nil {
		return err
	}
	rules, err := h.CheckoutRules(ctx)
	if err != nil {
		return err
	}
	nowHM := h.now().In(h.Location).Format("15:04")
	var news []Booking
	for _, b := range due {
		if !overstaying(b, today, nowHM, rules.CheckoutTime) {
			continue
		}
		var n int
		if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE once_key = ?`,
			"overdue:"+b.Ref+":"+today).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			news = append(news, b)
		}
	}
	cut := ts(h.now().AddDate(0, 0, -noteKeepDays))
	var old int
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE created_at < ?`, cut).Scan(&old); err != nil {
		return err
	}
	if len(news) == 0 && old == 0 {
		return nil
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		for _, b := range news {
			when := "at " + rules.CheckoutTime + " today"
			if b.CheckOut < today {
				when = "on " + noteDate(b.CheckOut)
			}
			if err := h.notify(tx, now, NoteOverdue, "Room "+b.RoomNumber+": "+b.Guest.Name+" has not checked out",
				"Due out "+when+".", "#/booking/"+b.Ref, "overdue:"+b.Ref+":"+today); err != nil {
				return err
			}
		}
		if old > 0 {
			if _, err := tx.Exec(`DELETE FROM notification_reads WHERE notification_id IN
				(SELECT id FROM notifications WHERE created_at < ?)`, cut); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM notifications WHERE created_at < ?`, cut); err != nil {
				return err
			}
		}
		return nil
	})
}

// forStaffSQL picks the notifications one person receives.
const forStaffSQL = `(n.staff_id = ? OR (n.staff_id = 0 AND instr(n.roles, ',' || ? || ',') > 0))`

// StaffNotifications lists someone's notifications from the last week,
// newest first (at most limit), with their unread count.
func (h *Hotel) StaffNotifications(ctx context.Context, st Staff, limit int) (Notifications, error) {
	out := Notifications{Items: []Notification{}}
	since := ts(h.now().AddDate(0, 0, -noteShowDays))
	// Count all eligible unread notifications, but transfer only the requested
	// message bodies. A single statement gives both results one read snapshot.
	// A non-positive limit used to return only the badge count; SQLite's
	// negative LIMIT means unlimited, so make that case explicit.
	if limit < 0 {
		limit = 0
	}
	const visible = ` FROM notifications n LEFT JOIN notification_reads r ON r.notification_id = n.id AND r.staff_id = ?
		WHERE ` + forStaffSQL + ` AND n.created_at >= ? AND COALESCE(r.deleted, 0) = 0`
	rows, err := h.db.QueryContext(ctx, `WITH unread AS (
		SELECT COUNT(*) AS total`+visible+` AND r.read_at IS NULL
	), recent AS (
		SELECT n.id, n.kind, n.title, n.body, n.link, n.created_at, r.read_at IS NOT NULL AS is_read`+visible+`
		ORDER BY n.id DESC LIMIT ?
	)
	SELECT unread.total, recent.id, COALESCE(recent.kind, ''), COALESCE(recent.title, ''),
		COALESCE(recent.body, ''), COALESCE(recent.link, ''), COALESCE(recent.created_at, ''), COALESCE(recent.is_read, 0)
	FROM unread LEFT JOIN recent ON 1=1 ORDER BY recent.id DESC`,
		st.ID, st.ID, st.BaseRole(), since, st.ID, st.ID, st.BaseRole(), since, limit)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var n Notification
		var id sql.NullInt64
		if err := rows.Scan(&out.Unread, &id, &n.Kind, &n.Title, &n.Body, &n.Link, &n.CreatedAt, &n.Read); err != nil {
			return out, err
		}
		// The LEFT JOIN still returns the badge count for an empty page.
		if id.Valid {
			n.ID = id.Int64
			out.Items = append(out.Items, n)
		}
	}
	return out, rows.Err()
}

// MarkNotificationsRead marks some of someone's notifications as read (all
// up to upTo when ids is empty, and all of them when that is 0 too). Ids that
// aren't theirs are ignored.
func (h *Hotel) MarkNotificationsRead(ctx context.Context, st Staff, ids []int64, upTo int64) error {
	if len(ids) > 500 {
		return invalid("too many notifications at once")
	}
	which := ""
	if len(ids) > 0 {
		which = " AND n.id IN (" + idList(ids) + ")"
	} else if upTo > 0 { // one that came after the person looked stays unread (T241)
		which = " AND n.id <= " + itoa(upTo)
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR IGNORE INTO notification_reads (notification_id, staff_id, read_at)
			SELECT n.id, ?, ? FROM notifications n WHERE `+forStaffSQL+which, st.ID, ts(h.now()), st.ID, st.BaseRole())
		return err
	})
}

// RemoveNotification takes one notification off someone's list.
func (h *Hotel) RemoveNotification(ctx context.Context, st Staff, id int64) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		var n int64
		err := tx.QueryRow(`SELECT n.id FROM notifications n WHERE n.id = ? AND `+forStaffSQL, id, st.ID, st.BaseRole()).Scan(&n)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO notification_reads (notification_id, staff_id, read_at, deleted) VALUES (?, ?, ?, 1)
			ON CONFLICT (notification_id, staff_id) DO UPDATE SET deleted = 1`, id, st.ID, ts(h.now()))
		return err
	})
}
