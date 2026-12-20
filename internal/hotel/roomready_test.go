package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

// readySetup: rooms 101-104 at 10:00 in Lagos, an admin with a PIN and a
// receptionist without the right to approve.
func readySetup(t *testing.T) (*Hotel, *clock, map[string]int64, Staff, Staff) {
	t.Helper()
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103", "104")
	list, _ := h.ListRooms(ctx)
	rooms := map[string]int64{}
	for _, r := range list {
		rooms[r.Number] = r.ID
	}
	mk := func(user, full, role string) Staff {
		id, err := h.CreateStaffNamed(ctx, user, full, "password-"+user, role)
		if err != nil {
			t.Fatal(err)
		}
		st, err := h.GetStaff(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	ada, desk := mk("ada", "Ada Boss", "admin"), mk("amaka", "Amaka Eze", "frontdesk")
	if err := h.SetPIN(ctx, ada.ID, "password-ada", "4321"); err != nil {
		t.Fatal(err)
	}
	return h, c, rooms, ada, desk
}

func setHK(t *testing.T, h *Hotel, room int64, status string) {
	t.Helper()
	if _, err := h.SetHousekeeping(context.Background(), room, status, ""); err != nil {
		t.Fatal(err)
	}
}

func deskBook(t *testing.T, h *Hotel, room int64, guest string, change func(*DeskBooking)) (Booking, error) {
	t.Helper()
	d := DeskBooking{RoomID: room, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: Guest{Name: guest, Phone: "0803"}}
	if change != nil {
		change(&d)
	}
	return h.CreateDeskBooking(context.Background(), d)
}

func auditCount(t *testing.T, h *Hotel, action, inDetails string) int {
	t.Helper()
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND instr(details, ?) > 0`, action, inDetails).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Every way into a room is refused while it is dirty or being cleaned, and
// nothing is left behind by the refusal.
func TestNotReadyRoomRefusedEverywhere(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{"dirty", "cleaning"} {
		h, _, rooms, _, _ := readySetup(t)
		setHK(t, h, rooms["101"], state)

		if _, err := deskBook(t, h, rooms["101"], "Walk-in", func(d *DeskBooking) { d.CheckInNow = true }); CodeOf(err) != "room_not_ready" {
			t.Fatalf("%s: walk-in: %v", state, err)
		}
		if n, _ := h.SearchBookings(ctx, "Walk-in"); len(n) != 0 {
			t.Fatalf("%s: a refused walk-in left a booking", state)
		}
		b, err := deskBook(t, h, rooms["101"], "Booked", nil) // booking it is fine
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.CheckIn(ctx, b.Ref); CodeOf(err) != "room_not_ready" {
			t.Fatalf("%s: advance booking: %v", state, err)
		}
		in, err := deskBook(t, h, rooms["102"], "In house", func(d *DeskBooking) { d.CheckInNow = true })
		if err != nil {
			t.Fatal(err)
		}
		setHK(t, h, rooms["103"], state)
		move := StayChangeRequest{RoomID: rooms["103"]}
		p, err := h.ChangeStay(ctx, in.Ref, move, true)
		if err != nil || !strings.Contains(p.NotReady, "Room 103") {
			t.Fatalf("%s: preview should warn: %+v %v", state, p, err)
		}
		if _, err := h.ChangeStay(ctx, in.Ref, move, false); CodeOf(err) != "room_not_ready" {
			t.Fatalf("%s: room change: %v", state, err)
		}
		if got, _ := h.GetBooking(ctx, in.Ref); got.RoomNumber != "102" {
			t.Fatalf("%s: the guest moved although it was refused", state)
		}
		g, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Wedding", Contact: Guest{Name: "Ngozi", Phone: "0805"},
			CheckIn: "2026-12-12", CheckOut: "2026-12-13", Rooms: []GroupRoom{{RoomID: rooms["104"]}}})
		if err != nil {
			t.Fatal(err)
		}
		setHK(t, h, rooms["104"], state)
		if _, err := h.CheckInGroup(ctx, g.Group.ID, GroupCheckIn{}); CodeOf(err) != "room_not_ready" || !strings.Contains(err.Error(), "104") {
			t.Fatalf("%s: group: %v", state, err)
		}
	}
}

// Only a manager can let a guest in, with a reason, and the log says who.
func TestRoomOverrideNeedsManagerAndReason(t *testing.T) {
	ctx := context.Background()
	h, _, rooms, ada, desk := readySetup(t)
	for name, c := range map[string]struct {
		st     Staff
		reason string
		ap     *Approval
		code   string
	}{
		"receptionist alone":        {desk, "guest is ill", nil, "approval_required"},
		"wrong PIN":                 {desk, "guest is ill", &Approval{"ada", "9999"}, "approval_refused"},
		"receptionist approves":     {desk, "guest is ill", &Approval{"amaka", "4321"}, "approval_refused"},
		"no reason":                 {ada, "  ", nil, "invalid"},
		"reason that says nothing":  {ada, "ok", nil, "invalid"},
		"manager's PIN, no reason":  {desk, "", &Approval{"ada", "4321"}, "invalid"},
		"someone who doesn't exist": {desk, "guest is ill", &Approval{"nobody", "4321"}, "approval_refused"},
	} {
		if ov, err := h.ApproveRoomOverride(ctx, c.st, c.reason, c.ap); CodeOf(err) != c.code || ov != nil {
			t.Errorf("%s: %v %v, want %s", name, ov, err, c.code)
		}
	}
	ok := func(st Staff, ap *Approval) *RoomOverride {
		ov, err := h.ApproveRoomOverride(ctx, st, "guest is ill and must lie down", ap)
		if err != nil {
			t.Fatal(err)
		}
		return ov
	}

	setHK(t, h, rooms["101"], "dirty")
	b, err := deskBook(t, h, rooms["101"], "Bola", func(d *DeskBooking) {
		d.CheckInNow, d.Override = true, ok(desk, &Approval{"ada", "4321"})
	})
	if err != nil || b.Status != "checked_in" {
		t.Fatalf("walk-in with a manager: %+v %v", b, err)
	}
	var who, subject, details string
	if err := h.db.QueryRow(`SELECT staff_name, subject, details FROM audit_log WHERE action = 'room_override'`).Scan(&who, &subject, &details); err != nil {
		t.Fatal(err)
	}
	if who != "Amaka Eze" || subject != b.Ref || !strings.Contains(details, "Room 101") ||
		!strings.Contains(details, "guest is ill and must lie down") || !strings.Contains(details, "Approved by Ada Boss") {
		t.Fatalf("log: %s | %s | %s", who, subject, details)
	}

	// A clean room needs no override: nothing is logged for one sent anyway.
	b2, _ := deskBook(t, h, rooms["102"], "Chidi", nil)
	if _, err := h.CheckInOverride(ctx, b2.Ref, ok(ada, nil)); err != nil || auditCount(t, h, "room_override", "") != 1 {
		t.Fatalf("clean room: %v", err)
	}

	// Never into a room with a guest in it, or one out of order.
	setHK(t, h, rooms["103"], "out_of_order")
	if _, err := h.ChangeStay(ctx, b2.Ref, StayChangeRequest{RoomID: rooms["103"], Override: ok(ada, nil)}, false); err == nil {
		t.Fatal("moved into an out-of-order room")
	}
	if _, err := h.ChangeStay(ctx, b2.Ref, StayChangeRequest{RoomID: rooms["101"], Override: ok(ada, nil)}, false); err == nil {
		t.Fatal("moved into a room with a guest in it")
	}
	if _, err := deskBook(t, h, rooms["103"], "Dayo", func(d *DeskBooking) { d.CheckInNow, d.Override = true, ok(ada, nil) }); err == nil {
		t.Fatal("walk-in into an out-of-order room")
	}
	b3, err := deskBook(t, h, rooms["104"], "Efe", nil)
	if err != nil {
		t.Fatal(err)
	}
	setHK(t, h, rooms["104"], "out_of_order")
	if _, err := h.CheckInOverride(ctx, b3.Ref, ok(ada, nil)); CodeOf(err) != "room_out_of_order" {
		t.Fatalf("booked guest into an out-of-order room: %v", err)
	}
	if n := auditCount(t, h, "room_override", ""); n != 1 {
		t.Fatalf("refused overrides were logged as done: %d", n)
	}
}

// A guest can be recorded as here; the desk hears when the room is clean;
// closing the day doesn't call them a no-show.
func TestGuestWaitsForRoom(t *testing.T) {
	ctx := context.Background()
	h, c, rooms, _, desk := readySetup(t)
	setHK(t, h, rooms["101"], "dirty")
	b, err := deskBook(t, h, rooms["101"], "Bola", func(d *DeskBooking) { d.Arrived = true })
	if err != nil || b.Status != "confirmed" || b.ArrivedAt == "" || b.RoomStatus != "dirty" {
		t.Fatalf("walk-in who waits: %+v %v", b, err)
	}
	c.advance(time.Minute)
	again, err := h.MarkArrived(ctx, b.Ref)
	if err != nil || again.ArrivedAt != b.ArrivedAt {
		t.Fatalf("recorded twice: %+v %v", again, err)
	}
	notes := func() (out []string) {
		n, err := h.StaffNotifications(ctx, desk, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range n.Items {
			if i.Kind == NoteGuestRoom {
				out = append(out, i.Title+" | "+i.Body+" | "+i.Link)
			}
		}
		return
	}
	setHK(t, h, rooms["101"], "cleaning")
	if n := notes(); len(n) != 0 {
		t.Fatalf("told too early: %v", n)
	}
	setHK(t, h, rooms["102"], "dirty")
	setHK(t, h, rooms["102"], "clean") // nobody is due in 102
	setHK(t, h, rooms["101"], "clean")
	setHK(t, h, rooms["101"], "inspected") // still ready: not told again
	n := notes()
	if len(n) != 1 || n[0] != "Room 101 is ready for Bola | Waiting since 10:00 am. You can check them in now. | #/booking/"+b.Ref {
		t.Fatalf("notice: %v", n)
	}
	if got, err := h.CheckIn(ctx, b.Ref); err != nil || got.Status != "checked_in" {
		t.Fatalf("check in once clean: %v", err)
	}
	if _, err := h.MarkArrived(ctx, b.Ref); CodeOf(err) != "bad_state" {
		t.Fatalf("arrived after check-in: %v", err)
	}

	later, _ := deskBook(t, h, rooms["103"], "Later", func(d *DeskBooking) { d.CheckIn, d.CheckOut = "2026-12-13", "2026-12-14" })
	if _, err := h.MarkArrived(ctx, later.Ref); CodeOf(err) != "too_early" {
		t.Fatalf("arrived before the stay: %v", err)
	}
	if _, err := deskBook(t, h, rooms["104"], "Later2", func(d *DeskBooking) {
		d.CheckIn, d.CheckOut, d.Arrived = "2026-12-13", "2026-12-14", true
	}); CodeOf(err) != "invalid" {
		t.Fatalf("waiting walk-in for another day: %v", err)
	}

	// Two unpaid guests due today; one came and is waiting.
	here, _ := deskBook(t, h, rooms["102"], "Here", func(d *DeskBooking) { d.Arrived = true })
	gone, _ := deskBook(t, h, rooms["104"], "Gone", nil)
	c.t = time.Date(2026, 12, 13, 1, 0, 0, 0, time.UTC)
	if _, err := h.CloseDay(ctx, CloseDayRequest{Date: "2026-12-12", NoShowUnpaid: true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := h.GetBooking(ctx, here.Ref); b.Status != "confirmed" {
		t.Fatalf("a guest who is waiting became %s", b.Status)
	}
	if b, _ := h.GetBooking(ctx, gone.Ref); b.Status != "no_show" {
		t.Fatalf("the guest who never came is %s", b.Status)
	}
}

// Housekeepers usually finish a room from their own list: that tells the
// desk too.
func TestFinishedTaskTellsDesk(t *testing.T) {
	ctx := context.Background()
	h, _, rooms, bisi, _, amaka, _, _ := hkSetup(t)
	room := rooms[0]
	setHK(t, h, room.ID, "dirty")
	if _, err := deskBook(t, h, room.ID, "Bola", func(d *DeskBooking) { d.Arrived = true }); err != nil {
		t.Fatal(err)
	}
	tasks, err := h.AssignRooms(ctx, "", []int64{room.ID}, bisi.ID, amaka)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("%v %v", tasks, err)
	}
	if _, err := h.FinishHKTask(ctx, tasks[0].ID, nil, "", bisi, false); err != nil {
		t.Fatal(err)
	}
	var n int
	h.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE kind = ?`, NoteGuestRoom).Scan(&n)
	if n != 1 {
		t.Fatalf("%d notices", n)
	}
}

// A group can go in room by room: the ready ones now, the rest wait.
func TestGroupCheckInReadyRoomsOnly(t *testing.T) {
	ctx := context.Background()
	h, _, rooms, ada, _ := readySetup(t)
	g, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Wedding", Contact: Guest{Name: "Ngozi", Phone: "0805"},
		CheckIn: "2026-12-12", CheckOut: "2026-12-13", Rooms: []GroupRoom{{RoomID: rooms["101"]}, {RoomID: rooms["102"]}, {RoomID: rooms["103"]}}})
	if err != nil {
		t.Fatal(err)
	}
	setHK(t, h, rooms["102"], "dirty")
	setHK(t, h, rooms["103"], "out_of_order")
	bill, err := h.CheckInGroup(ctx, g.Group.ID, GroupCheckIn{ReadyOnly: true})
	if err != nil || bill.Statuses["checked_in"] != 1 || bill.Statuses["confirmed"] != 2 {
		t.Fatalf("ready rooms only: %+v %v", bill.Statuses, err)
	}
	for _, r := range bill.Rooms {
		if r.Booking.Status == "confirmed" && r.Booking.ArrivedAt == "" {
			t.Fatalf("room %s isn't recorded as waiting", r.Booking.RoomNumber)
		}
	}
	ov, err := h.ApproveRoomOverride(ctx, ada, "bride needs a room to dress", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckInGroup(ctx, g.Group.ID, GroupCheckIn{Override: ov}); CodeOf(err) != "room_out_of_order" {
		t.Fatalf("override into an out-of-order room: %v", err)
	}
	if n := auditCount(t, h, "room_override", ""); n != 0 {
		t.Fatal("an override that was rolled back is in the log")
	}
	setHK(t, h, rooms["103"], "dirty")
	if bill, err = h.CheckInGroup(ctx, g.Group.ID, GroupCheckIn{Override: ov}); err != nil || bill.Statuses["checked_in"] != 3 {
		t.Fatalf("with a manager: %v", err)
	}
	if auditCount(t, h, "room_override", "bride needs") != 2 {
		t.Fatal("each room must be in the log")
	}
}
