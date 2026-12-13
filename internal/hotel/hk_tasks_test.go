package hotel

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// hkSetup: rooms 101-103, two housekeepers, a front-desk supervisor, and
// soap (₦200) and toilet rolls (₦350) in stock.
func hkSetup(t *testing.T) (*Hotel, *clock, []Room, Actor, Actor, Actor, StockItem, StockItem) {
	t.Helper()
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)
	mk := func(user, full, role string) Actor {
		id, err := h.CreateStaffNamed(ctx, user, full, "password-"+user, role)
		if err != nil {
			t.Fatal(err)
		}
		return Actor{ID: id, Name: full}
	}
	bisi := mk("bisi", "Bisi Ade", "housekeeping")
	chika := mk("chika", "Chika Obi", "housekeeping")
	amaka := mk("amaka", "Amaka Eze", "frontdesk")
	item := func(name string, cost int64, qty float64) StockItem {
		it, err := h.SaveStockItem(ctx, StockItem{Name: name, Unit: "pcs", CostKobo: cost, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		if it, err = h.MoveStock(ctx, it.ID, "receive", qty, "", amaka); err != nil {
			t.Fatal(err)
		}
		return it
	}
	return h, c, rooms, bisi, chika, amaka, item("Soap", 200_00, 50), item("Toilet roll", 350_00, 20)
}

func roomHK(t *testing.T, h *Hotel, id int64) string {
	t.Helper()
	var s string
	if err := h.db.QueryRow(`SELECT hk_status FROM rooms WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func onHand(t *testing.T, h *Hotel, id int64) float64 {
	t.Helper()
	list, err := h.stockWhere(context.Background(), "id = ?", id)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	return list[0].OnHand
}

// T18: assignment, the to clean -> cleaning -> done -> inspected states (and
// sending a room back), inspection by someone else, and supplies coming off
// stock.
func TestHousekeepingTasks(t *testing.T) {
	ctx := context.Background()
	h, c, rooms, bisi, chika, amaka, soap, roll := hkSetup(t)
	r101, r102, r103 := rooms[0], rooms[1], rooms[2]

	// Assigning: today and up to a week ahead, active staff only.
	if _, err := h.AssignRooms(ctx, "2026-12-11", []int64{r101.ID}, bisi.ID, amaka); err == nil {
		t.Fatal("assigned a day in the past")
	}
	if _, err := h.AssignRooms(ctx, "2026-12-20", []int64{r101.ID}, bisi.ID, amaka); err == nil {
		t.Fatal("assigned more than a week ahead")
	}
	if _, err := h.AssignRooms(ctx, "", []int64{r101.ID}, 999, amaka); err == nil {
		t.Fatal("assigned to unknown staff")
	}
	tasks, err := h.AssignRooms(ctx, "", []int64{r101.ID, r102.ID}, bisi.ID, amaka)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 2 || tasks[0].Status != "to_clean" || tasks[0].StaffName != "Bisi Ade" || tasks[0].Date != "2026-12-12" ||
		tasks[0].AssignedBy != "Amaka Eze" {
		t.Fatalf("assigned: %+v", tasks)
	}
	if roomHK(t, h, r101.ID) != "dirty" {
		t.Fatal("a room given out for cleaning is not marked dirty")
	}
	// Tomorrow's assignment doesn't touch the room today.
	if _, err := h.AssignRooms(ctx, "2026-12-13", []int64{r103.ID}, chika.ID, amaka); err != nil || roomHK(t, h, r103.ID) != "clean" {
		t.Fatalf("tomorrow: %v %s", err, roomHK(t, h, r103.ID))
	}
	if _, err := h.AssignRooms(ctx, "", []int64{r103.ID}, chika.ID, amaka); err != nil {
		t.Fatal(err)
	}

	// My rooms.
	mine, _ := h.ListHKTasks(ctx, "", bisi.ID)
	theirs, _ := h.ListHKTasks(ctx, "", chika.ID)
	all, _ := h.ListHKTasks(ctx, "", 0)
	if len(mine) != 2 || len(theirs) != 1 || theirs[0].RoomNumber != "103" || len(all) != 3 {
		t.Fatalf("lists: mine %d theirs %d all %d", len(mine), len(theirs), len(all))
	}
	t101 := mine[0].ID

	// Chika can't work on Bisi's room; a supervisor could.
	if _, err := h.StartHKTask(ctx, t101, chika, false); !errors.Is(err, errTaskNotYours) {
		t.Fatalf("someone else's room: %v", err)
	}
	task, err := h.StartHKTask(ctx, t101, bisi, false)
	if err != nil || task.Status != "cleaning" || task.StartedAt == "" || roomHK(t, h, r101.ID) != "cleaning" {
		t.Fatalf("start: %v %+v %s", err, task, roomHK(t, h, r101.ID))
	}
	if _, err := h.AssignRooms(ctx, "", []int64{r101.ID}, chika.ID, amaka); err == nil ||
		!strings.Contains(err.Error(), "being cleaned by Bisi Ade") {
		t.Fatalf("moved a room already being cleaned: %v", err)
	}
	if _, err := h.InspectHKTask(ctx, t101, true, "", amaka); err == nil {
		t.Fatal("inspected a room still being cleaned")
	}

	// Done, with supplies: 2 soaps and a roll from the standard, plus one
	// extra soap listed again. Stock comes off, marked as housekeeping.
	c.advance(25 * time.Minute)
	task, err = h.FinishHKTask(ctx, t101, []HKSupply{{StockItemID: soap.ID, Qty: 2}, {StockItemID: roll.ID, Qty: 1},
		{StockItemID: soap.ID, Qty: 1}, {StockItemID: roll.ID, Qty: 0}}, "AC remote missing", bisi, false)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "done" || task.Note != "AC remote missing" || len(task.Supplies) != 2 || task.Supplies[0].Qty != 3 ||
		roomHK(t, h, r101.ID) != "clean" {
		t.Fatalf("done: %+v", task)
	}
	if onHand(t, h, soap.ID) != 47 || onHand(t, h, roll.ID) != 19 {
		t.Fatalf("stock: soap %v roll %v", onHand(t, h, soap.ID), onHand(t, h, roll.ID))
	}
	moves, _ := h.StockMoves(ctx, soap.ID)
	if moves[0].Kind != "issue" || moves[0].Qty != -3 || moves[0].Ref != "HK-"+itoa(t101) ||
		moves[0].Note != "Housekeeping, room 101" || moves[0].StaffName != "Bisi Ade" {
		t.Fatalf("stock move: %+v", moves[0])
	}
	if _, err := h.FinishHKTask(ctx, t101, nil, "", bisi, false); err == nil {
		t.Fatal("finished twice")
	}
	if _, err := h.FinishHKTask(ctx, mine[1].ID, []HKSupply{{StockItemID: soap.ID, Qty: -1}}, "", bisi, false); err == nil {
		t.Fatal("a negative quantity was accepted")
	}

	// Inspection: never by the cleaner; sending back needs a reason.
	if _, err := h.InspectHKTask(ctx, t101, true, "", bisi); !errors.Is(err, errOwnInspect) {
		t.Fatalf("cleaner inspected own room: %v", err)
	}
	if _, err := h.InspectHKTask(ctx, t101, false, " ", amaka); err == nil {
		t.Fatal("sent back with no reason")
	}
	task, err = h.InspectHKTask(ctx, t101, false, "Bathroom floor still wet", amaka)
	if err != nil || task.Status != "to_clean" || task.SentBack != 1 || task.DoneAt != "" || task.InspectNote != "Bathroom floor still wet" ||
		roomHK(t, h, r101.ID) != "dirty" {
		t.Fatalf("sent back: %v %+v", err, task)
	}
	// Finished straight from "to clean" this time, then passed.
	if task, err = h.FinishHKTask(ctx, t101, []HKSupply{{StockItemID: soap.ID, Qty: 1}}, "", bisi, false); err != nil || task.StartedAt == "" {
		t.Fatalf("again: %v %+v", err, task)
	}
	task, err = h.InspectHKTask(ctx, t101, true, "", amaka)
	if err != nil || task.Status != "inspected" || task.InspectedBy != "Amaka Eze" || roomHK(t, h, r101.ID) != "inspected" {
		t.Fatalf("inspected: %v %+v", err, task)
	}

	// A room out of order can't be started; an untouched one can still be moved.
	if _, err := h.SetHousekeeping(ctx, r102.ID, "out_of_order", "leaking pipe"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.StartHKTask(ctx, mine[1].ID, bisi, false); err == nil {
		t.Fatal("started a room out of order")
	}
	if _, err := h.SetHousekeeping(ctx, r102.ID, "dirty", ""); err != nil {
		t.Fatal(err)
	}
	if moved, err := h.AssignRooms(ctx, "", []int64{r102.ID}, chika.ID, amaka); err != nil || moved[0].StaffName != "Chika Obi" {
		t.Fatalf("move: %v %+v", err, moved)
	}
	if _, err := h.FinishHKTask(ctx, mine[1].ID, nil, "", chika, false); err != nil {
		t.Fatal(err)
	}

	// The supply report, by room and by housekeeper, at the cost when used.
	rep, err := h.SupplyReport(ctx, "2026-12-12", "2026-12-13", "room")
	if err != nil {
		t.Fatal(err)
	}
	want := []SupplyLine{{"101", "Soap", "pcs", 4, 800_00}, {"101", "Toilet roll", "pcs", 1, 350_00}}
	if !reflect.DeepEqual(rep.Lines, want) || rep.TotalKobo != 1_150_00 || rep.Rooms != 2 {
		t.Fatalf("by room: %+v", rep)
	}
	// A price rise later doesn't change what was spent.
	soap.CostKobo = 500_00
	if _, err := h.SaveStockItem(ctx, soap); err != nil {
		t.Fatal(err)
	}
	rep, _ = h.SupplyReport(ctx, "2026-12-12", "2026-12-13", "staff")
	if len(rep.Lines) != 2 || rep.Lines[0].Key != "Bisi Ade" || rep.TotalKobo != 1_150_00 {
		t.Fatalf("by housekeeper: %+v", rep)
	}
	if rep, _ = h.SupplyReport(ctx, "2026-12-13", "2026-12-14", "room"); len(rep.Lines) != 0 {
		t.Fatalf("another day: %+v", rep)
	}
	// The Today page counts rooms being cleaned as still to clean.
	if _, err := h.StartHKTask(ctx, theirs[0].ID, chika, false); err != nil {
		t.Fatal(err)
	}
	if tv, _ := h.TodayView(ctx); tv.Dirty != 1 {
		t.Fatalf("rooms to clean: %d", tv.Dirty)
	}
}

// Standard supplies per room type, and that tasks, supplies and standards
// (including a removed standard) reach the VPS copy and a restore.
func TestAmenitiesAndReplication(t *testing.T) {
	ctx := context.Background()
	h, c, rooms, bisi, _, amaka, soap, roll := hkSetup(t)
	types, _ := h.ListRoomTypes(ctx, false)
	std := types[0].ID
	if err := h.SetAmenities(ctx, std, []HKSupply{{StockItemID: soap.ID, Qty: 2}, {StockItemID: soap.ID, Qty: 1}}, amaka); err == nil {
		t.Fatal("an item listed twice was accepted")
	}
	if err := h.SetAmenities(ctx, std, []HKSupply{{StockItemID: soap.ID, Qty: 2}, {StockItemID: roll.ID, Qty: 1}}, amaka); err != nil {
		t.Fatal(err)
	}
	list, _ := h.ListAmenities(ctx)
	if len(list) != 1 || len(list[0].Items) != 2 || list[0].Items[0].Name != "Soap" || list[0].Items[0].Qty != 2 {
		t.Fatalf("amenities: %+v", list)
	}
	// Replace: toilet rolls dropped, soap now 3.
	if err := h.SetAmenities(ctx, std, []HKSupply{{StockItemID: soap.ID, Qty: 3}}, amaka); err != nil {
		t.Fatal(err)
	}
	if list, _ = h.ListAmenities(ctx); len(list[0].Items) != 1 || list[0].Items[0].Qty != 3 {
		t.Fatalf("after replacing: %+v", list)
	}
	if a, _ := h.ListAudit(ctx, 5); a[0].Action != "amenities_set" || a[0].Details != "3 Soap" {
		t.Fatalf("audit: %+v", a[0])
	}

	tasks, _ := h.AssignRooms(ctx, "", []int64{rooms[0].ID}, bisi.ID, amaka)
	c.advance(time.Minute)
	if _, err := h.FinishHKTask(ctx, tasks[0].ID, []HKSupply{{StockItemID: soap.ID, Qty: 3}}, "", bisi, false); err != nil {
		t.Fatal(err)
	}

	// The VPS copy, from the change log.
	vps := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := vps.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	// A replacement hotel PC, restored from that copy.
	rows, seq, err := vps.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pc := newTestHotel(t, c)
	if err := pc.Restore(ctx, rows, seq); err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]*Hotel{"VPS copy": vps, "restored PC": pc} {
		a1, _ := h.ListAmenities(ctx)
		a2, _ := other.ListAmenities(ctx)
		t1, _ := h.ListHKTasks(ctx, "", 0)
		t2, _ := other.ListHKTasks(ctx, "", 0)
		r1, _ := h.SupplyReport(ctx, "2026-12-01", "2027-01-01", "room")
		r2, _ := other.SupplyReport(ctx, "2026-12-01", "2027-01-01", "room")
		if !reflect.DeepEqual(a1, a2) || !reflect.DeepEqual(t1, t2) || !reflect.DeepEqual(r1, r2) {
			t.Fatalf("%s differs:\n%+v\n%+v\n%+v\n%+v\n%+v\n%+v", name, a1, a2, t1, t2, r1, r2)
		}
	}
}
