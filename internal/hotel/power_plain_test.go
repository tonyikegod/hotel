package hotel

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func powerHotel(t *testing.T, rooms ...string) (*Hotel, *clock, map[string]int64) {
	t.Helper()
	c := &clock{time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, rooms...)
	ids := map[string]int64{}
	list, err := h.ListRooms(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		ids[r.Number] = r.ID
	}
	return h, c, ids
}

func addSwitch(t *testing.T, h *Hotel, name, id string, room int64, auto bool) PowerDevice {
	t.Helper()
	d := PowerDevice{Name: name, DeviceID: id, LocalKey: "0123456789abcdef", IP: "127.0.0.1", Auto: auto}
	if room != 0 {
		d.RoomID = &room
	}
	d, err := h.SavePowerDevice(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func eventsOf(t *testing.T, h *Hotel, kind string) []Event {
	t.Helper()
	all, err := h.EventsAfter(context.Background(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range all {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// A fridge, a fire alarm or medical equipment is never automatic, never
// switched off and can't get a schedule, whatever is asked.
func TestWhatMustStayOnStaysOn(t *testing.T) {
	ctx := context.Background()
	h, _, rooms := powerHotel(t, "101")
	lamp := addSwitch(t, h, "Room 101 lights", "lamp", rooms["101"], true)
	fridge := addSwitch(t, h, "Room 101 fridge", "fridge", rooms["101"], true)
	if !fridge.MustStayOn || fridge.Auto || lamp.MustStayOn || !lamp.Auto {
		t.Fatalf("by name: fridge %+v, lamp %+v", fridge, lamp)
	}
	by := Actor{Name: "Ada"}
	if err := h.RecordPowerOverride(ctx, fridge.ID, false, by, "save money", 0); err != ErrMustStayOn {
		t.Errorf("switched off: %v", err)
	}
	if err := h.RecordPowerOverride(ctx, fridge.ID, true, by, "was off", 0); err != nil {
		t.Errorf("switching it on is fine: %v", err)
	}
	if _, err := h.SavePowerSchedule(ctx, PowerSchedule{DeviceID: fridge.ID, OnAt: "06:00", OffAt: "22:00", Enabled: true}, by); err == nil {
		t.Error("got a schedule")
	}
	list, err := h.CheckoutPowerForRoom(ctx, rooms["101"])
	if err != nil || len(list) != 1 || list[0].ID != lamp.ID {
		t.Errorf("goes off at check-out: %+v %v", list, err)
	}
	// Marked later: no longer automatic, and its schedule is paused.
	if _, err := h.SavePowerSchedule(ctx, PowerSchedule{DeviceID: lamp.ID, OnAt: "06:00", OffAt: "22:00", Enabled: true}, by); err != nil {
		t.Fatal(err)
	}
	lamp.MustStayOn = true
	if lamp, err = h.SavePowerDevice(ctx, lamp); err != nil || lamp.Auto {
		t.Fatalf("%+v %v", lamp, err)
	}
	if s, _ := h.ListPowerSchedules(ctx); len(s) != 1 || s[0].Enabled {
		t.Errorf("schedule: %+v", s)
	}
	// An admin may take the mark off.
	fridge.MustStayOn = false
	if fridge, err = h.SavePowerDevice(ctx, fridge); err != nil || fridge.MustStayOn {
		t.Errorf("%+v %v", fridge, err)
	}
}

// A switch by hand lasts as long as was chosen, can be ended early, and isn't
// stretched by a clock that is set back.
func TestByHandEndsWhenItShould(t *testing.T) {
	ctx := context.Background()
	h, c, rooms := powerHotel(t, "101")
	d := addSwitch(t, h, "AC", "ac", rooms["101"], true)
	by := Actor{Name: "Ada"}
	for _, l := range []time.Duration{-time.Minute, time.Second, 5 * time.Hour} {
		if err := h.RecordPowerOverride(ctx, d.ID, true, by, "test", l); err == nil {
			t.Errorf("%v was taken", l)
		}
	}
	active := func() bool {
		x, err := h.PowerDeviceWithKey(ctx, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		return h.ActivePowerOverride(x)
	}
	if err := h.RecordPowerOverride(ctx, d.ID, true, by, "  repair\n of the AC ", 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	e := eventsOf(t, h, EventPowerOverride)
	if len(e) != 1 || !strings.Contains(e[0].Details, "Ada requested on: repair of the AC (until 12:00)") {
		t.Errorf("the owner reads: %+v", e)
	}
	c.advance(119 * time.Minute)
	if !active() {
		t.Error("ended too early")
	}
	c.advance(time.Minute)
	if active() {
		t.Error("still on after its time")
	}
	h.RecordPowerOverride(ctx, d.ID, true, by, "again", time.Hour)
	if ok, err := h.EndPowerOverride(ctx, d.ID, by); !ok || err != nil || active() {
		t.Errorf("ended early: %v %v", ok, err)
	}
	if ok, err := h.EndPowerOverride(ctx, d.ID, by); ok || err != nil {
		t.Errorf("nothing to end: %v %v", ok, err)
	}
	h.RecordPowerOverride(ctx, d.ID, true, by, "again", time.Hour)
	c.advance(-72 * time.Hour)
	if active() {
		t.Error("a clock set back made it last three days")
	}
	x, _ := h.PowerDeviceWithKey(ctx, d.ID)
	if err := h.ClearExpiredPowerOverride(ctx, x); err != nil {
		t.Fatal(err)
	}
	if x, _ = h.PowerDeviceWithKey(ctx, d.ID); x.OverrideUntil != "" {
		t.Error("and is not cleared")
	}
}

// When the Wi-Fi or the electricity of the whole site fails, the owner gets
// one message, not one a switch. A switch that fails later is told by itself.
func TestManySilentSwitchesAreOneAlert(t *testing.T) {
	ctx := context.Background()
	h, c, _ := powerHotel(t, "101")
	var all []PowerDevice
	for i := range 40 {
		all = append(all, addSwitch(t, h, fmt.Sprintf("Switch %02d", i), fmt.Sprint("d", i), 0, false))
	}
	fail := func(list []PowerDevice) {
		for range UnreachableAfter {
			for _, d := range list {
				if err := h.RecordPower(ctx, d.ID, "", "no route to host"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	answer := func(list []PowerDevice) {
		for _, d := range list {
			if err := h.RecordPower(ctx, d.ID, "on", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	notes := func() (n int) {
		h.db.QueryRow(`SELECT COUNT(DISTINCT title) FROM notifications WHERE title LIKE '%answer%again%' OR title LIKE '%responding again%'`).Scan(&n)
		return
	}
	fail(all[:39])
	e := eventsOf(t, h, EventDeviceUnreachable)
	if len(e) != 5 || !strings.Contains(e[4].Subject, "5 of 40") || !strings.Contains(e[4].Details, "can't tell which") {
		t.Fatalf("%d alerts for 39 switches: %+v", len(e), e)
	}
	if list, _ := h.ListPowerIncidents(ctx, 100); len(list) != 39 {
		t.Errorf("%d recorded, want all 39", len(list))
	}
	// Still down hours later; another one fails by itself.
	c.advance(2 * time.Hour)
	fail(all[39:])
	if e = eventsOf(t, h, EventDeviceUnreachable); len(e) != 6 || !strings.Contains(e[5].Subject, "Switch 39") {
		t.Errorf("the later one: %+v", e[5:])
	}
	answer(all)
	if n := notes(); n != 5 { // four single ones after the site is back, and the site
		t.Errorf("%d messages that they are back", n)
	}
	if list, _ := h.ListPowerIncidents(ctx, 100); list[0].ResolvedAt == "" {
		t.Error("an incident is still open")
	}
	// The next time it is told again.
	c.advance(time.Hour)
	fail(all[:10])
	if e = eventsOf(t, h, EventDeviceUnreachable); len(e) != 11 {
		t.Errorf("second time: %d", len(e))
	}
}

// The screen says what is so, what should be so, and how old the news is.
func TestPowerRoomsSayWhatIsSo(t *testing.T) {
	ctx := context.Background()
	h, c, rooms := powerHotel(t, "101", "102", "103")
	ac := addSwitch(t, h, "AC", "a", rooms["101"], true)
	empty := addSwitch(t, h, "AC", "b", rooms["102"], true)
	addSwitch(t, h, "Corridor lights", "c", 0, false)
	addSwitch(t, h, "Kitchen freezer", "d", 0, false)
	today := h.Today()
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["101"], CheckIn: today, CheckOut: addDays(today, 2), CheckInNow: true, Guest: Guest{Name: "Private Person", Phone: "08031234567"}}); err != nil {
		t.Fatal(err)
	}
	h.RecordPower(ctx, ac.ID, "on", "")
	get := func() []PowerRoom {
		t.Helper()
		list, err := h.PowerRooms(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	list := get()
	if len(list) != 3 || list[0].Number != "101" || list[2].ID != 0 || len(list[2].Devices) != 2 {
		t.Fatalf("%+v", list)
	}
	if s := list[0].Devices[0]; !list[0].Guest || s.State != "on" || !s.Fresh || s.Want != "on" {
		t.Errorf("101: %+v", list[0])
	}
	if s := list[1].Devices[0]; list[1].Guest || s.State != "unknown" || s.Fresh || s.Want != "off" {
		t.Errorf("102: %+v", list[1])
	}
	if c, f := list[2].Devices[0], list[2].Devices[1]; c.Want != "" || f.Want != "on" || !f.MustStayOn {
		t.Errorf("shared: %+v", list[2])
	}
	c.advance(6 * time.Minute)
	if get()[0].Devices[0].Fresh {
		t.Error("news of 6 minutes ago is called fresh")
	}
	if _, err := h.StartCleaning(ctx, rooms["102"], Actor{Name: "Bisi"}, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	more, err := h.MoreCleaning(ctx, rooms["102"], Actor{Name: "Bisi"}, time.Hour)
	if r := get()[1]; err != nil || r.CleaningUntil != more.EndsAt || r.CleaningBy != "Bisi" || r.Devices[0].Want != "on" {
		t.Errorf("being cleaned: %+v %v", r, err)
	}
	h.RecordPowerOverride(ctx, empty.ID, false, Actor{Name: "Ada"}, "repair", time.Hour)
	if s := get()[1].Devices[0]; s.Want != "off" || s.ByHandUntil == "" {
		t.Errorf("by hand: %+v", s)
	}
	if _, err := h.MoreCleaning(ctx, rooms["103"], Actor{Name: "Bisi"}, time.Hour); err == nil {
		t.Error("longer cleaning that never began")
	}
}

// Amounts of electricity, what was used in empty rooms, and the cost to the
// kobo; a room without readings is not called zero.
func TestEnergyReport(t *testing.T) {
	ctx := context.Background()
	h, _, rooms := powerHotel(t, "101", "102", "103")
	a, b := addSwitch(t, h, "AC", "a", rooms["101"], true), addSwitch(t, h, "Lights", "b", rooms["102"], true)
	addSwitch(t, h, "AC", "c", rooms["103"], true)
	today := h.Today()
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms["101"], CheckIn: today, CheckOut: addDays(today, 1), CheckInNow: true, Guest: Guest{Name: "G", Phone: "08031234567"}}); err != nil {
		t.Fatal(err)
	}
	put := func(d PowerDevice, day string, kwh float64) {
		t.Helper()
		if _, err := h.db.Exec(`INSERT INTO room_energy(room_id,device_id,day,kwh,watts,updated_at) VALUES(?,?,?,?,100,?)`, *d.RoomID, d.ID, day, kwh, ts(h.now())); err != nil {
			t.Fatal(err)
		}
	}
	put(a, today, 2.5)
	put(a, addDays(today, -1), 1)
	put(b, today, 0.333)
	price, kinds := int64(22_550), []string{"ac"}
	if _, err := h.SetPowerSettings(ctx, PowerSettings{CheckoutOff: kinds, PriceKobo: &price}, Actor{Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	r, err := h.EnergyReport(ctx, addDays(today, -6), today)
	if err != nil {
		t.Fatal(err)
	}
	near := func(x, y float64) bool { return x-y < 1e-9 && y-x < 1e-9 }
	if !near(r.Total.KWh, 3.833) || !near(r.Total.EmptyKWh, 1.333) || r.Total.CostKobo != 86_434 { // 3,833 Wh × ₦225.50
		t.Errorf("total %+v", r.Total)
	}
	if len(r.Rooms) != 2 || r.Rooms[0].Name != "101" || r.Rooms[0].Days != 2 || !near(r.Rooms[0].EmptyKWh, 1) || len(r.Days) != 2 || len(r.Kinds) != 2 {
		t.Errorf("%+v", r)
	}
	if fmt.Sprint(r.NoReading) != "[103]" {
		t.Errorf("no reading: %v", r.NoReading)
	}
	for _, bad := range [][2]string{{today, addDays(today, -1)}, {"2027-02-30", today}, {addDays(today, -200), today}, {"x", "y"}} {
		if _, err := h.EnergyReport(ctx, bad[0], bad[1]); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
	// A reading no room can have is left out.
	if err := h.RecordEnergy(ctx, b, map[string]any{"19": 9_000_000.}); err != nil {
		t.Fatal(err)
	}
	var watts float64
	h.db.QueryRow(`SELECT watts FROM room_energy WHERE device_id=? AND day=?`, b.ID, today).Scan(&watts)
	if watts != 100 {
		t.Errorf("900 kW was believed: %v", watts)
	}
}
