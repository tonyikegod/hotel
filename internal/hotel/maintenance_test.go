package hotel

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// T19: a request's whole life (reported, assigned, in progress, done with a
// cost), who may do what, and the link to out of order.
func TestMaintenanceRequests(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	r101 := rooms[0]
	mk := func(user, role string) Actor {
		id, err := h.CreateStaffNamed(ctx, user, user, "password-"+user, role)
		if err != nil {
			t.Fatal(err)
		}
		return Actor{ID: id, Name: user}
	}
	bisi, musa, amaka := mk("bisi", "housekeeping"), mk("musa", "store"), mk("amaka", "frontdesk")

	// Bad reports.
	for _, f := range []FaultReport{
		{RoomID: r101.ID}, // no title
		{Title: "Leak"},   // no room or area
		{Title: "Leak", Area: "Kitchen", OutOfOrder: true}, // only rooms
		{Title: "Leak", RoomID: r101.ID, Priority: "asap"},
		{Title: "Leak", RoomID: 999},
	} {
		if _, err := h.ReportFault(ctx, f, bisi); err == nil {
			t.Fatalf("accepted %+v", f)
		}
	}

	// Bisi finds a leaking pipe in 101 and takes the room out of order.
	m, err := h.ReportFault(ctx, FaultReport{RoomID: r101.ID, Title: "Pipe leaking under sink", Priority: "high", OutOfOrder: true}, bisi)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != "open" || !m.OutOfOrder || m.ReportedBy != "bisi" || m.Place() != "Room 101" || roomHK(t, h, r101.ID) != "out_of_order" {
		t.Fatalf("reported: %+v %s", m, roomHK(t, h, r101.ID))
	}
	if ev, _ := h.EventsAfter(ctx, 0, 100); len(ev) != 1 || ev[0].Kind != EventOutOfOrder {
		t.Fatalf("events: %+v", ev)
	}
	// Out of order means it isn't sold.
	if av, _ := h.Availability(ctx, "2026-12-12", "2026-12-13", false); av[0].Free != 1 {
		t.Fatalf("availability: %+v", av)
	}
	// A second fault in the same room, also keeping it out of order, and one in the kitchen.
	m2, _ := h.ReportFault(ctx, FaultReport{RoomID: r101.ID, Title: "Socket sparking", Priority: "urgent", OutOfOrder: true}, amaka)
	k, _ := h.ReportFault(ctx, FaultReport{Area: "Kitchen", Title: "Fridge not cold"}, bisi)
	if list, _ := h.ListFaults(ctx, "active", 0); len(list) != 3 || list[0].ID != m2.ID || list[1].ID != m.ID || list[2].ID != k.ID {
		t.Fatalf("most urgent first: %+v", list)
	}

	// Given to Musa; Bisi can't start or finish his job, Musa can.
	if _, err := h.AssignFault(ctx, m.ID, 0, "", amaka); err == nil {
		t.Fatal("assigned to nobody")
	}
	if m, err = h.AssignFault(ctx, m.ID, musa.ID, "", amaka); err != nil || m.Status != "assigned" || m.AssignedTo != "musa" {
		t.Fatalf("assign: %v %+v", err, m)
	}
	if _, err := h.StartFault(ctx, m.ID, bisi, false); !errors.Is(err, errNotAssignee) {
		t.Fatalf("someone else's job: %v", err)
	}
	c.advance(time.Hour)
	if m, err = h.StartFault(ctx, m.ID, musa, false); err != nil || m.Status != "in_progress" || m.StartedAt == "" {
		t.Fatalf("start: %v %+v", err, m)
	}
	if _, err := h.FinishFault(ctx, m.ID, "Fixed", 0, bisi, false); !errors.Is(err, errNotAssignee) {
		t.Fatalf("finished someone else's job: %v", err)
	}
	if _, err := h.FinishFault(ctx, m.ID, " ", 0, musa, false); err == nil {
		t.Fatal("finished without saying what was done")
	}
	if _, err := h.FinishFault(ctx, m.ID, "Fixed", -1, musa, false); err == nil {
		t.Fatal("negative cost accepted")
	}
	c.advance(3 * time.Hour)
	m, err = h.FinishFault(ctx, m.ID, "Replaced the trap and seal", 8_500_00, musa, false)
	if err != nil || m.Status != "done" || m.CostKobo != 8_500_00 || m.DoneBy != "musa" || m.OutOfOrder {
		t.Fatalf("done: %v %+v", err, m)
	}
	// The socket still keeps 101 out of order.
	if roomHK(t, h, r101.ID) != "out_of_order" {
		t.Fatal("room came back while another request still keeps it out of order")
	}
	if _, err := h.FinishFault(ctx, m.ID, "again", 0, musa, true); err == nil {
		t.Fatal("finished twice")
	}
	// An outside electrician; the manager closes it. Now the room comes back, to be cleaned.
	if m2, err = h.AssignFault(ctx, m2.ID, 0, "Emeka (electrician)", amaka); err != nil || m2.AssignedStaffID != 0 {
		t.Fatalf("outside: %v %+v", err, m2)
	}
	if m2, err = h.FinishFault(ctx, m2.ID, "New socket", 4_000_00, amaka, true); err != nil || m2.Status != "done" {
		t.Fatalf("done by manager: %v", err)
	}
	if roomHK(t, h, r101.ID) != "dirty" {
		t.Fatalf("room after the last repair: %s", roomHK(t, h, r101.ID))
	}

	// Out of order can be switched on later, and off while work goes on.
	m3, _ := h.ReportFault(ctx, FaultReport{RoomID: rooms[1].ID, Title: "AC dripping"}, bisi)
	if m3, _ = h.SetFaultOutOfOrder(ctx, m3.ID, true); !m3.OutOfOrder || roomHK(t, h, rooms[1].ID) != "out_of_order" {
		t.Fatalf("on: %+v", m3)
	}
	if m3, _ = h.SetFaultOutOfOrder(ctx, m3.ID, false); m3.OutOfOrder || roomHK(t, h, rooms[1].ID) != "dirty" {
		t.Fatalf("off: %+v", m3)
	}
	if _, err := h.SetFaultOutOfOrder(ctx, k.ID, true); err == nil {
		t.Fatal("the kitchen was put out of order")
	}
	// Nobody's job: whoever starts it takes it. Cancelling needs a reason.
	if k, _ = h.StartFault(ctx, k.ID, bisi, false); k.AssignedTo != "bisi" || k.AssignedStaffID != bisi.ID {
		t.Fatalf("taken: %+v", k)
	}
	if _, err := h.CancelFault(ctx, m3.ID, "", amaka); err == nil {
		t.Fatal("cancelled without a reason")
	}
	if m3, err = h.CancelFault(ctx, m3.ID, "Reported twice", amaka); err != nil || m3.Status != "cancelled" {
		t.Fatalf("cancel: %v", err)
	}

	if closed, _ := h.ListFaults(ctx, "closed", 0); len(closed) != 3 {
		t.Fatalf("closed: %d", len(closed))
	}
	if hist, _ := h.ListFaults(ctx, "", r101.ID); len(hist) != 2 {
		t.Fatalf("room history: %d", len(hist))
	}

	// The report: 4 reported today, 2 done for ₦12,500, one cancelled, one
	// still open; 101 had the most.
	rep, err := h.MaintenanceReport(ctx, "2026-12-12", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Reported != 4 || rep.Done != 2 || rep.Cancelled != 1 || rep.StillOpen != 1 || rep.CostKobo != 12_500_00 ||
		rep.ByPlace[0] != (MaintenancePlace{"Room 101", 2, 12_500_00}) || rep.ByPriority["urgent"] != 1 || rep.AvgHoursToFix != 4 {
		t.Fatalf("report: %+v", rep)
	}
	if rep, _ = h.MaintenanceReport(ctx, "2026-12-13", "2026-12-14"); rep.Reported != 0 {
		t.Fatalf("next day: %+v", rep)
	}

	// Everything reaches the VPS copy.
	vps := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	a, _ := h.ListFaults(ctx, "closed", 0)
	b, _ := vps.ListFaults(ctx, "closed", 0)
	if !reflect.DeepEqual(a, b) || roomHK(t, vps, r101.ID) != "dirty" {
		t.Fatalf("VPS copy differs:\n%+v\n%+v", a, b)
	}
}

func TestHousekeepingPreservesMaintenanceHold(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		t.Fatal(err)
	}
	roomID := rooms[0].ID
	staffID, err := h.CreateStaffNamed(ctx, "bisi", "bisi", "password-bisi", "housekeeping")
	if err != nil {
		t.Fatal(err)
	}
	actor := Actor{ID: staffID, Name: "bisi"}
	first, err := h.ReportFault(ctx, FaultReport{RoomID: roomID, Title: "Pipe leak", OutOfOrder: true}, actor)
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.ReportFault(ctx, FaultReport{RoomID: roomID, Title: "Broken lock", OutOfOrder: true}, actor)
	if err != nil {
		t.Fatal(err)
	}
	assertHeld := func() {
		t.Helper()
		for _, status := range []string{"dirty", "cleaning", "clean", "inspected"} {
			if _, err := h.SetHousekeeping(ctx, roomID, status, ""); err == nil {
				t.Fatalf("housekeeping bypassed active maintenance hold with %s", status)
			}
			if got := roomHK(t, h, roomID); got != "out_of_order" {
				t.Fatalf("room state after rejected %s: %s", status, got)
			}
		}
		av, err := h.Availability(ctx, "2026-12-12", "2026-12-13", false)
		if err != nil || len(av) != 1 || av[0].Free != 1 {
			t.Fatalf("held room must not be sold: %+v, %v", av, err)
		}
	}
	assertHeld()
	if _, err := h.SetHousekeeping(ctx, rooms[1].ID, "dirty", ""); err != nil {
		t.Fatalf("unrelated room: %v", err)
	}
	if _, err := h.SetFaultOutOfOrder(ctx, first.ID, false); err != nil {
		t.Fatal(err)
	}
	assertHeld()
	if _, err := h.SetFaultOutOfOrder(ctx, second.ID, false); err != nil {
		t.Fatal(err)
	}
	if got := roomHK(t, h, roomID); got != "dirty" {
		t.Fatalf("released room must need cleaning: %s", got)
	}
	if _, err := h.SetHousekeeping(ctx, roomID, "clean", ""); err != nil {
		t.Fatalf("cleaning after release: %v", err)
	}
}
