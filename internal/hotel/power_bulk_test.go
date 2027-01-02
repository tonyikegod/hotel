package hotel

import (
	"context"
	"testing"
	"time"
)

func TestScheduleFiresAtHotelLocalTime(t *testing.T) {
	ctx := context.Background()
	// 15:30 UTC = 16:30 in Lagos.
	c := &clock{t: time.Date(2026, 12, 12, 15, 30, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	d, err := h.SavePowerDevice(ctx, PowerDevice{Name: "Corridor lights", DeviceID: "c1", LocalKey: "0123456789abcdef", Auto: false})
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "lights" {
		t.Fatalf("kind guessed %q", d.Kind)
	}
	admin := Actor{ID: 1, Name: "Ada"}
	if _, err := h.SavePowerSchedule(ctx, PowerSchedule{DeviceID: d.ID, OnAt: "18:00", OffAt: "18:00", Enabled: true}, admin); err == nil {
		t.Fatal("same on and off time accepted")
	}
	if _, err := h.SavePowerSchedule(ctx, PowerSchedule{DeviceID: d.ID, OnAt: "6pm", OffAt: "06:00", Enabled: true}, admin); err == nil {
		t.Fatal("bad time accepted")
	}
	s, err := h.SavePowerSchedule(ctx, PowerSchedule{DeviceID: d.ID, OnAt: "18:00", OffAt: "06:00", Enabled: true}, admin)
	if err != nil {
		t.Fatal(err)
	}
	fire := func() []ScheduleAction {
		t.Helper()
		acts, err := h.DueScheduleActions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range acts {
			h.MarkScheduleFired(ctx, a.ScheduleID, a.At)
		}
		return acts
	}
	// On creation, the latest switch (06:00 this morning: off) is made once.
	if a := fire(); len(a) != 1 || a[0].On || !a[0].At.Equal(time.Date(2026, 12, 12, 5, 0, 0, 0, time.UTC)) {
		t.Fatalf("on creation: %+v", a)
	}
	if a := fire(); len(a) != 0 {
		t.Fatalf("fired twice: %+v", a)
	}
	// 16:59 UTC is 17:59 in Lagos: nothing yet.
	c.t = time.Date(2026, 12, 12, 16, 59, 0, 0, time.UTC)
	if a := fire(); len(a) != 0 {
		t.Fatalf("fired before 18:00 hotel time: %+v", a)
	}
	// 17:00 UTC is 18:00 in Lagos: on, once.
	c.t = time.Date(2026, 12, 12, 17, 0, 30, 0, time.UTC)
	if a := fire(); len(a) != 1 || !a[0].On || !a[0].At.Equal(time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("at 18:00 hotel time: %+v", a)
	}
	if on, _ := h.ScheduledOn(ctx); !on[d.ID] {
		t.Fatal("not in its on window at 18:00")
	}
	c.advance(time.Minute)
	if a := fire(); len(a) != 0 {
		t.Fatalf("fired again a minute later: %+v", a)
	}
	// Overnight: off at 06:00 hotel time (05:00 UTC) the next day.
	c.t = time.Date(2026, 12, 13, 5, 0, 0, 0, time.UTC)
	if a := fire(); len(a) != 1 || a[0].On {
		t.Fatalf("at 06:00 hotel time: %+v", a)
	}
	if on, _ := h.ScheduledOn(ctx); on[d.ID] {
		t.Fatal("still in its window after 06:00")
	}
	// The hotel PC was off over 18:00: the switch is made when it is back
	// within 12 hours, and only the latest one.
	c.t = time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC) // 21:00 Lagos
	if a := fire(); len(a) != 1 || !a[0].On {
		t.Fatalf("catching up after downtime: %+v", a)
	}
	// Off for days: nothing older than 12 hours is made.
	c.t = time.Date(2026, 12, 16, 4, 0, 0, 0, time.UTC) // 05:00 Lagos: last switch 18:00 yesterday, 11h ago
	if a := fire(); len(a) != 1 || !a[0].On {
		t.Fatalf("after days off: %+v", a)
	}
	c.t = time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC) // 04:00 Lagos: last switch was 10h ago, on
	h.MarkScheduleFired(ctx, s.ID, time.Date(2026, 12, 17, 17, 0, 0, 0, time.UTC))
	if a := fire(); len(a) != 0 {
		t.Fatalf("after marking: %+v", a)
	}
	// Disabled schedules do nothing; removing one is replicated.
	s.Enabled = false
	h.SavePowerSchedule(ctx, s, admin)
	c.t = time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	if a := fire(); len(a) != 0 {
		t.Fatalf("disabled schedule fired: %+v", a)
	}
	if err := h.DeletePowerSchedule(ctx, s.ID, admin); err != nil {
		t.Fatal(err)
	}
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	if last := changes[len(changes)-2]; last.Entity != "power_schedules" || last.Op != "delete" {
		t.Fatalf("delete not in the change log: %+v", last)
	}
	if list, _ := h.ListPowerSchedules(ctx); len(list) != 0 {
		t.Fatal("schedule not removed")
	}
}

func TestCheckoutSwitchesOffChosenTypes(t *testing.T) {
	ctx := context.Background()
	h, _, breaker, room := powerSetup(t)
	ac, err := h.SavePowerDevice(ctx, PowerDevice{Name: "Room 101 AC", RoomID: &room.ID, DeviceID: "ac1", LocalKey: "0123456789abcdef", Auto: true})
	if err != nil || ac.Kind != "ac" {
		t.Fatalf("ac: %+v %v", ac, err)
	}
	fridge, _ := h.SavePowerDevice(ctx, PowerDevice{Name: "Room 101 fridge socket", RoomID: &room.ID, DeviceID: "s1", LocalKey: "0123456789abcdef", Auto: true})
	if fridge.Kind != "socket" || breaker.Kind != "other" {
		t.Fatalf("kinds: %s %s", fridge.Kind, breaker.Kind)
	}
	names := func() map[string]bool {
		list, _ := h.CheckoutPowerForRoom(ctx, room.ID)
		out := map[string]bool{}
		for _, d := range list {
			out[d.Name] = true
		}
		return out
	}
	// A fridge stays on by itself; the rest switches off.
	if n := names(); len(n) != 2 || n[fridge.Name] {
		t.Fatalf("by default everything but the fridge switches off: %v", n)
	}
	fridge.MustStayOn, fridge.Auto = false, true // an admin says it may
	if _, err := h.SavePowerDevice(ctx, fridge); err != nil {
		t.Fatal(err)
	}
	if n := names(); len(n) != 3 {
		t.Fatalf("by default everything switches off: %v", n)
	}
	if _, err := h.SetPowerSettings(ctx, PowerSettings{CheckoutOff: []string{"ac", "lights"}}, Actor{Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	if n := names(); len(n) != 1 || !n["Room 101 AC"] {
		t.Fatalf("only AC and lights: %v", n)
	}
	if all, _ := h.RoomPowerDevices(ctx, room.ID); len(all) != 3 || all[0].LocalKey == "" {
		t.Fatal("all-off must reach every device in the room")
	}
	if _, err := h.SetPowerSettings(ctx, PowerSettings{CheckoutOff: []string{"fan"}}, Actor{}); err == nil {
		t.Fatal("unknown type accepted")
	}
	if _, err := h.SavePowerDevice(ctx, PowerDevice{ID: ac.ID, Name: ac.Name, DeviceID: "ac1", Kind: "heater"}); err == nil {
		t.Fatal("unknown device type accepted")
	}
}
