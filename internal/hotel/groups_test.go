package hotel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func roomIDs(t *testing.T, h *Hotel) map[string]int64 {
	t.Helper()
	rooms, err := h.ListRooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, r := range rooms {
		out[r.Number] = r.ID
	}
	return out
}

func errCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

var organiser = Guest{Name: "Chika Okafor", Phone: "+2348031112222"}

func TestGroupBookingIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103", "104")
	id := roomIDs(t, h)
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["103"], CheckIn: "2026-12-20", CheckOut: "2026-12-22", Guest: guest}); err != nil {
		t.Fatal(err)
	}
	changesBefore, _ := h.ChangesAfter(ctx, 0, 10000)

	// Room 103 is taken: nothing is booked, not even 101 and 102.
	_, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Okafor wedding", Contact: organiser, CheckIn: "2026-12-20", CheckOut: "2026-12-22",
		Rooms: []GroupRoom{{RoomID: id["101"]}, {RoomID: id["102"]}, {RoomID: id["103"]}}})
	if errCode(err) != "conflict" || !strings.Contains(err.Error(), "room 103") {
		t.Fatalf("group with a taken room: %v", err)
	}
	if bs, _ := h.ListBookings(ctx, "2026-12-01", "2027-01-01", ""); len(bs) != 1 {
		t.Fatalf("%d bookings after the refused group, want 1", len(bs))
	}
	if gs, _ := h.ListGroups(ctx, false); len(gs) != 0 {
		t.Fatalf("refused group was kept: %+v", gs)
	}
	if after, _ := h.ChangesAfter(ctx, 0, 10000); len(after) != len(changesBefore) {
		t.Fatalf("refused group left %d changes in the log", len(after)-len(changesBefore))
	}

	for _, bad := range []GroupBooking{
		{Name: "", Contact: organiser, Rooms: []GroupRoom{{RoomID: id["101"]}}},
		{Name: "X", Contact: Guest{Name: "No phone"}, Rooms: []GroupRoom{{RoomID: id["101"]}}},
		{Name: "X", Contact: organiser},
		{Name: "X", Contact: organiser, Rooms: []GroupRoom{{RoomID: id["101"]}, {RoomID: id["101"]}}},
		{Name: "X", Contact: organiser, Rooms: []GroupRoom{{RoomID: id["101"], RateKobo: -1}}},
		{Name: "X", Contact: organiser, Rooms: []GroupRoom{{RoomID: id["101"]}}, DepositKobo: 100, DepositMethod: "cheque"},
	} {
		bad.CheckIn, bad.CheckOut = "2026-12-20", "2026-12-22"
		if _, err := h.CreateGroupBooking(ctx, bad); errCode(err) != "invalid" {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}

	// All free: three rooms, one under a guest of their own, one at a desk
	// rate, and a deposit shared out from the first room.
	bill, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Okafor wedding", Company: "Okafor & Sons", Contact: organiser,
		CheckIn: "2026-12-20", CheckOut: "2026-12-22", DepositKobo: 30_000_00, DepositMethod: "cash", By: Actor{Name: "Desk"},
		Rooms: []GroupRoom{{RoomID: id["101"]}, {RoomID: id["102"], Guest: Guest{Name: "Bola Ade"}}, {RoomID: id["104"], RateKobo: 20_000_00}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(bill.Rooms) != 3 || bill.RoomKobo != 140_000_00 || bill.PaymentsKobo != 30_000_00 || bill.BalanceKobo != 110_000_00 {
		t.Fatalf("group bill: %d rooms, room %d, paid %d, balance %d", len(bill.Rooms), bill.RoomKobo, bill.PaymentsKobo, bill.BalanceKobo)
	}
	if r := bill.Rooms[0]; r.Booking.RoomNumber != "101" || r.PaymentsKobo != 30_000_00 || r.Booking.Guest.Name != organiser.Name {
		t.Fatalf("room 101: %+v", r)
	}
	if r := bill.Rooms[1]; r.Booking.Guest.Name != "Bola Ade" || r.Booking.Guest.Phone != organiser.Phone || r.PaymentsKobo != 0 {
		t.Fatalf("room 102: %+v", r)
	}
	if r := bill.Rooms[2]; r.RoomKobo != 40_000_00 || r.Booking.GroupName != "Okafor wedding" || r.Booking.GroupID != bill.Group.ID {
		t.Fatalf("room 104: %+v", r)
	}
	if !strings.HasPrefix(bill.Group.Ref, "GR-") || bill.Group.ContactPhone != organiser.Phone || bill.Group.Company != "Okafor & Sons" {
		t.Fatalf("group: %+v", bill.Group)
	}
	// One alert for the whole group, not one per room.
	ev, _ := h.EventsAfter(ctx, 0, 100)
	if len(ev) != 2 || ev[1].Kind != EventDeskBooking || ev[1].Subject != bill.Group.Ref ||
		!strings.Contains(ev[1].Details, "3 rooms (101, 102, 104)") || !strings.Contains(ev[1].Details, "Deposit ₦30,000 by cash") {
		t.Fatalf("events: %+v", ev)
	}

	// One more room for the same group, at the desk.
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["103"], CheckIn: "2026-12-22", CheckOut: "2026-12-23", Guest: guest, GroupID: bill.Group.ID})
	if err != nil {
		t.Fatal(err)
	}
	if bill, _ = h.GroupBill(ctx, bill.Group.ID); len(bill.Rooms) != 4 || bill.CheckOut != "2026-12-23" || b.GroupName != "Okafor wedding" {
		t.Fatalf("after adding a room: %d rooms, out %s, %+v", len(bill.Rooms), bill.CheckOut, b)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["103"], CheckIn: "2026-12-24", CheckOut: "2026-12-25", Guest: guest, GroupID: 999}); errCode(err) != "invalid" {
		t.Fatalf("booking into a missing group: %v", err)
	}
	// With no guest named, a room added later goes on the contact's guest
	// record, not on a new one.
	b2, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["101"], CheckIn: "2026-12-22", CheckOut: "2026-12-23", GroupID: bill.Group.ID})
	if err != nil || b2.GuestID != bill.Rooms[0].Booking.GuestID || b2.Guest.Name != organiser.Name {
		t.Fatalf("room on the contact: %v %+v", err, b2)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: id["102"], CheckIn: "2026-12-24", CheckOut: "2026-12-25"}); errCode(err) != "invalid" {
		t.Fatalf("a booking outside a group still needs a guest: %v", err)
	}

	// Details can be changed; the list shows the group.
	if _, err := h.UpdateGroup(ctx, bill.Group.ID, Group{Name: " "}); errCode(err) != "invalid" {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := h.UpdateGroup(ctx, 999, Group{Name: "X"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing group: %v", err)
	}
	g := bill.Group
	g.Notes = "Bride's family. Late arrival."
	if bill, err = h.UpdateGroup(ctx, g.ID, g); err != nil || bill.Group.Notes != g.Notes {
		t.Fatalf("update: %v %+v", err, bill.Group)
	}
	if gs, _ := h.ListGroups(ctx, true); len(gs) != 1 || gs[0].Rooms != 5 || gs[0].Active != 5 || gs[0].CheckIn != "2026-12-20" {
		t.Fatalf("list: %+v", gs)
	}
}

func TestGroupPaymentsAndCheckOut(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "201", "202")
	id := roomIDs(t, h)
	desk := Actor{Name: "Desk"}
	bill, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Shell team", Contact: organiser, CheckIn: "2026-12-12", CheckOut: "2026-12-14",
		Rooms: []GroupRoom{{RoomID: id["101"]}, {RoomID: id["102"]}}})
	if err != nil {
		t.Fatal(err)
	}
	gid := bill.Group.ID
	ref101, ref102 := bill.Rooms[0].Booking.Ref, bill.Rooms[1].Booking.Ref

	// One payment, shared out in room order.
	if bill, err = h.PayGroup(ctx, gid, 60_000_00, "cash", "", desk); err != nil {
		t.Fatal(err)
	}
	if bill.Rooms[0].BalanceKobo != 0 || bill.Rooms[1].PaymentsKobo != 10_000_00 || bill.BalanceKobo != 40_000_00 {
		t.Fatalf("after ₦60,000: %+v", bill)
	}
	// A payment with a reference counts once, however often it is sent.
	for range 2 {
		if bill, err = h.PayGroup(ctx, gid, 10_000_00, "transfer", "TRF-77", desk); err != nil {
			t.Fatal(err)
		}
	}
	if bill.BalanceKobo != 30_000_00 {
		t.Fatalf("repeated transfer counted twice: balance %d", bill.BalanceKobo)
	}
	for _, bad := range []struct {
		amount int64
		method string
	}{{0, "cash"}, {-5, "cash"}, {100, "barter"}} {
		if _, err := h.PayGroup(ctx, gid, bad.amount, bad.method, "", desk); errCode(err) != "invalid" {
			t.Errorf("paid %d by %s: %v", bad.amount, bad.method, err)
		}
	}
	if _, err := h.PayGroup(ctx, 999, 100, "cash", "", desk); !errors.Is(err, ErrNotFound) {
		t.Fatalf("paying a missing group: %v", err)
	}

	// Nobody is in yet.
	if _, err := h.CheckOutGroup(ctx, gid, false); errCode(err) != "bad_state" {
		t.Fatalf("check-out before check-in: %v", err)
	}
	// Check-in is all or none: with an ID number required and missing,
	// nobody is checked in, and the refusal names the room.
	if _, err := h.SetRequiredRegistration(ctx, []string{"id_number"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckInGroup(ctx, gid, GroupCheckIn{}); err == nil || !strings.HasPrefix(err.Error(), "Room 101: ") {
		t.Fatalf("check-in without ID: %v", err)
	}
	if b, _ := h.GetBooking(ctx, ref102); b.Status != "confirmed" {
		t.Fatalf("room 102 checked in after a refused group check-in: %s", b.Status)
	}
	h.SetRequiredRegistration(ctx, nil)
	if bill, err = h.CheckInGroup(ctx, gid, GroupCheckIn{}); err != nil || bill.Statuses["checked_in"] != 2 {
		t.Fatalf("group check-in: %v %v", err, bill.Statuses)
	}
	if _, err := h.CheckInGroup(ctx, gid, GroupCheckIn{}); errCode(err) != "bad_state" {
		t.Fatalf("second group check-in: %v", err)
	}

	// A bar bill on room 102; the group owes ₦35,000.
	if _, err := h.AddFolioLine(ctx, ref102, FolioLine{Kind: "charge", Description: "Bar", AmountKobo: 5_000_00}, desk); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckOutGroup(ctx, gid, false); errCode(err) != "balance_due" || !strings.Contains(err.Error(), "₦35,000") {
		t.Fatalf("check-out with ₦35,000 owing: %v", err)
	}
	if b, _ := h.GetBooking(ctx, ref101); b.Status != "checked_in" {
		t.Fatal("a refused group check-out checked a room out")
	}
	// The group has one bill: room 101 pays ₦35,000 more, which covers room
	// 102. Room 102 alone may not leave, but the group may.
	if _, err := h.AddFolioLine(ctx, ref101, FolioLine{Kind: "payment", Method: "pos", AmountKobo: 35_000_00}, desk); err != nil {
		t.Fatal(err)
	}
	if _, err := h.CheckOut(ctx, ref102, false); errCode(err) != "balance_due" {
		t.Fatalf("room 102 alone: %v", err)
	}
	if bill, err = h.CheckOutGroup(ctx, gid, false); err != nil || bill.Statuses["checked_out"] != 2 || bill.BalanceKobo != 0 {
		t.Fatalf("group check-out: %v %+v", err, bill)
	}
	rooms, _ := h.ListRooms(ctx)
	for _, r := range rooms {
		if (r.Number == "101" || r.Number == "102") && r.HKStatus != "dirty" {
			t.Errorf("room %s is %s after check-out, want dirty", r.Number, r.HKStatus)
		}
	}
	if gs, _ := h.ListGroups(ctx, true); len(gs) != 0 {
		t.Fatalf("a group that has left is still current: %+v", gs)
	}
	if gs, _ := h.ListGroups(ctx, false); len(gs) != 1 {
		t.Fatalf("all groups: %+v", gs)
	}

	// A manager may let a group leave owing; the alert says so.
	other, err := h.CreateGroupBooking(ctx, GroupBooking{Name: "Choir", Contact: organiser, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Rooms: []GroupRoom{{RoomID: id["201"]}, {RoomID: id["202"]}}})
	if err != nil {
		t.Fatal(err)
	}
	h.CheckInGroup(ctx, other.Group.ID, GroupCheckIn{})
	if other, err = h.CheckOutGroup(ctx, other.Group.ID, true); err != nil || other.BalanceKobo != 50_000_00 || other.Statuses["checked_out"] != 2 {
		t.Fatalf("forced group check-out: %v %+v", err, other)
	}
	ev, _ := h.EventsAfter(ctx, 0, 100)
	var kinds []string
	for _, e := range ev {
		if strings.HasPrefix(e.Subject, "GR-") {
			kinds = append(kinds, e.Kind)
		}
	}
	// Per group: booked, paid ×2 (the repeated transfer counts once), checked in, checked out.
	if got := strings.Join(kinds, " "); got != "desk_booking payment payment check_in check_out desk_booking check_in check_out" {
		t.Fatalf("group events: %s", got)
	}
	if last := ev[len(ev)-1]; !strings.Contains(last.Details, "Left owing ₦50,000") {
		t.Fatalf("forced check-out alert: %q", last.Details)
	}
}

func TestGroupReplicatesAndRestores(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	src := newTestHotel(t, c)
	seed(t, src, "101", "102")
	id := roomIDs(t, src)
	bill, err := src.CreateGroupBooking(ctx, GroupBooking{Name: "Okafor wedding", Contact: organiser, CheckIn: "2026-12-20", CheckOut: "2026-12-22",
		DepositKobo: 10_000_00, DepositMethod: "transfer", Rooms: []GroupRoom{{RoomID: id["101"]}, {RoomID: id["102"]}}})
	if err != nil {
		t.Fatal(err)
	}

	// The VPS copy, through the change log.
	vps := newTestHotel(t, c)
	changes, _ := src.ChangesAfter(ctx, 0, 10000)
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	// A replacement PC, from a snapshot of the VPS copy.
	snap, seq, err := vps.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pc := newTestHotel(t, c)
	if err := pc.Restore(ctx, snap, seq); err != nil {
		t.Fatal(err)
	}
	for name, h := range map[string]*Hotel{"VPS copy": vps, "restored PC": pc} {
		got, err := h.GroupBill(ctx, bill.Group.ID)
		if err != nil || got.Group != bill.Group || len(got.Rooms) != 2 || got.BalanceKobo != bill.BalanceKobo ||
			got.Rooms[1].Booking.GroupName != "Okafor wedding" {
			t.Fatalf("%s: %v %+v", name, err, got)
		}
	}
}
