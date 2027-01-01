package hotel

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"
)

func kindsFor(t *testing.T, h *Hotel, st Staff) []string {
	t.Helper()
	list, err := h.StaffNotifications(context.Background(), st, 100)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, n := range list.Items {
		seen[n.Kind] = true
	}
	out := []string{}
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// T27: each role receives only its own notifications, and personal ones
// reach only their person.
func TestStaffNotificationsByRole(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	rt := seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)
	staff := map[string]Staff{}
	for _, s := range []struct{ user, role string }{{"ada", "admin"}, {"amaka", "frontdesk"}, {"bisi", "housekeeping"},
		{"chika", "housekeeping"}, {"tunde", "pos"}, {"kemi", "kitchen"}, {"musa", "store"}} {
		id, err := h.CreateStaffNamed(ctx, s.user, s.user, "password-"+s.user, s.role)
		if err != nil {
			t.Fatal(err)
		}
		staff[s.user], _ = h.GetStaff(ctx, id)
	}
	act := func(user string) Actor { return Actor{ID: staff[user].ID, Name: user} }

	// A new online booking (to pay at the hotel).
	b, err := h.Hold(ctx, HoldRequest{RequestID: "r1", RoomTypeID: rt.ID, CheckIn: "2026-12-20", CheckOut: "2026-12-22", Guest: guest}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Confirm(ctx, b.Ref, "pay_at_hotel", 0); err != nil {
		t.Fatal(err)
	}
	h.Confirm(ctx, b.Ref, "pay_at_hotel", 0) // a repeat: told once
	// Low stock.
	soap, _ := h.SaveStockItem(ctx, StockItem{Name: "Soap", Unit: "pcs", ReorderLevel: 5, Active: true})
	h.MoveStock(ctx, soap.ID, "receive", 6, "", act("musa"))
	h.MoveStock(ctx, soap.ID, "issue", 2, "Housekeeping", act("musa"))
	// A dish ready in the kitchen.
	out, _ := h.SaveOutlet(ctx, Outlet{Name: "Restaurant", Active: true})
	rice, err := h.SaveMenuItem(ctx, MenuItem{OutletID: out.ID, Name: "Jollof rice", PriceKobo: 3_000_00, Kitchen: true, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := h.OpenOrder(ctx, out.ID, "Table 4", act("tunde"))
	o, _ = h.AddToOrder(ctx, o.Ref, rice.ID, 2, "", act("tunde"))
	if err := h.SetKitchenStatus(ctx, o.Lines[0].ID, "ready"); err != nil {
		t.Fatal(err)
	}
	// Housekeeping: rooms given to Bisi, one cleaned, sent back.
	tasks, _ := h.AssignRooms(ctx, "", []int64{rooms[0].ID, rooms[1].ID}, staff["bisi"].ID, act("amaka"))
	h.FinishHKTask(ctx, tasks[0].ID, nil, "", act("bisi"), false)
	if _, err := h.InspectHKTask(ctx, tasks[0].ID, false, "Bin not emptied", act("amaka")); err != nil {
		t.Fatal(err)
	}
	// Maintenance: reported, given to Musa, fixed.
	f, _ := h.ReportFault(ctx, FaultReport{RoomID: rooms[2].ID, Title: "Tap leaking", Priority: "high"}, act("bisi"))
	h.AssignFault(ctx, f.ID, staff["musa"].ID, "", act("amaka"))
	if _, err := h.FinishFault(ctx, f.ID, "New washer", 0, act("musa"), false); err != nil {
		t.Fatal(err)
	}
	// A power device that stops answering.
	dev, _ := h.SavePowerDevice(ctx, PowerDevice{Name: "Corridor lights", DeviceID: "d1", IP: "10.0.0.9", LocalKey: "0123456789abcdef", Version: "3.3"})
	for range UnreachableAfter {
		h.RecordPower(ctx, dev.ID, "", "i/o timeout")
	}
	// A guest staying one night, still in the next day after 12:00.
	walkIn, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Obi Okafor", Phone: "+2348011111111"}, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	c.advance(24 * time.Hour) // the 13th, 10:00 in Lagos: due out today, not late yet
	h.CheckOverdueCheckouts(ctx)
	if got := kindsFor(t, h, staff["amaka"]); contains(got, NoteOverdue) {
		t.Fatal("overdue before the check-out time")
	}
	c.advance(3 * time.Hour) // 13:00 in Lagos, check-out time 12:00
	h.CheckOverdueCheckouts(ctx)
	h.CheckOverdueCheckouts(ctx) // once only

	want := map[string][]string{
		"ada":   {NoteOverdue, NoteFault, NoteFaultFixed, NoteLowStock, NoteOnlineBooking, NotePower, NoteRoomCleaned},
		"amaka": {NoteOverdue, NoteDishReady, NoteFault, NoteFaultFixed, NoteOnlineBooking, NotePower, NoteRoomCleaned},
		"bisi":  {NoteRoomsGiven, NoteSentBack},
		"chika": {},
		"tunde": {NoteDishReady},
		"kemi":  {},
		"musa":  {NoteFaultJob, NoteLowStock},
	}
	for user, kinds := range want {
		sort.Strings(kinds)
		if got := kindsFor(t, h, staff[user]); !reflect.DeepEqual(got, kinds) {
			t.Errorf("%s (%s) got %v, want %v", user, staff[user].Role, got, kinds)
		}
	}
	amaka, _ := h.StaffNotifications(ctx, staff["amaka"], 100)
	if amaka.Unread != 7 || amaka.Items[0].Kind != NoteOverdue || amaka.Items[0].Link != "#/booking/"+walkIn.Ref {
		t.Fatalf("amaka: unread %d, first %+v", amaka.Unread, amaka.Items[0])
	}
	var online Notification
	for _, n := range amaka.Items {
		if n.Kind == NoteOnlineBooking {
			online = n
		}
	}
	if online.Body != "Ada Obi · Room 101 · Sun 20 Dec to Tue 22 Dec · ₦50,000, to pay at the hotel" || online.Link != "#/booking/"+b.Ref {
		t.Fatalf("online booking: %+v", online)
	}
	bisi, _ := h.StaffNotifications(ctx, staff["bisi"], 100)
	if bisi.Items[0].Title != "Room 101 sent back" || bisi.Items[0].Body != "amaka: Bin not emptied" ||
		bisi.Items[1].Body != "amaka gave you rooms: 101, 102." {
		t.Fatalf("bisi: %+v", bisi.Items)
	}

	// Reading and removing are per person; someone else's ids are ignored.
	if err := h.MarkNotificationsRead(ctx, staff["bisi"], []int64{amaka.Items[0].ID, bisi.Items[0].ID}, 0); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.StaffNotifications(ctx, staff["bisi"], 100); n.Unread != 1 || !n.Items[0].Read {
		t.Fatalf("bisi after reading one: %+v", n)
	}
	if n, _ := h.StaffNotifications(ctx, staff["amaka"], 100); n.Unread != 7 {
		t.Fatalf("Bisi's reading touched Amaka's: %d", n.Unread)
	}
	if err := h.RemoveNotification(ctx, staff["bisi"], amaka.Items[0].ID); err != ErrNotFound {
		t.Fatalf("removed someone else's: %v", err)
	}
	h.MarkNotificationsRead(ctx, staff["amaka"], nil, 0)
	if err := h.RemoveNotification(ctx, staff["amaka"], amaka.Items[0].ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := h.StaffNotifications(ctx, staff["amaka"], 100); n.Unread != 0 || len(n.Items) != 6 {
		t.Fatalf("amaka after read all and remove: %d unread, %d items", n.Unread, len(n.Items))
	}
	if n, _ := h.StaffNotifications(ctx, staff["ada"], 100); n.Unread != 7 {
		t.Fatalf("Amaka's removal touched Ada's: %d", n.Unread)
	}

	// They stay at the hotel: nothing in the change log.
	changes, _ := h.ChangesAfter(ctx, 0, 100000)
	for _, ch := range changes {
		if ch.Entity == "notifications" || ch.Entity == "notification_reads" {
			t.Fatalf("a notification is in the change log: %+v", ch)
		}
	}

	// A week later the list is empty; after 30 days they are removed.
	c.advance(8 * 24 * time.Hour)
	if n, _ := h.StaffNotifications(ctx, staff["ada"], 100); len(n.Items) != 0 {
		t.Fatalf("old notifications still listed: %+v", n.Items)
	}
	c.advance(30 * 24 * time.Hour)
	h.CheckOverdueCheckouts(ctx)
	var left int
	h.db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE created_at < ?`, ts(c.t.AddDate(0, 0, -noteKeepDays))).Scan(&left)
	if left != 0 {
		t.Fatalf("%d old notifications kept", left)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
