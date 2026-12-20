package edge

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

// The hotel leaves a room's power on for two minutes after check-out, and
// ends a cleaning allowance just before switching off. A sweep in that time
// told the owner "power on with no guest" (T103). Power nobody is about to
// switch off must still be reported.
func TestSweepIgnoresPowerAboutToGoOff(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	const key = "0123456789abcdef"
	plug, err := tuya.StartFake("plug1", key, "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	p := newPower(&Server{Hotel: h, log: slog.Default(), cfg: Config{TuyaPort: plug.Port}}, time.Hour, time.Hour)
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 2000000})
	if err != nil {
		t.Fatal(err)
	}
	room, err := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "Breaker", DeviceID: "plug1", LocalKey: key, IP: "127.0.0.1",
		Version: "3.5", SwitchDP: "1", Kind: "ac", RoomID: &room.ID, Auto: true}); err != nil {
		t.Fatal(err)
	}
	alarms := func() int {
		list, err := h.EventsAfter(ctx, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range list {
			if e.Kind == hotel.EventPowerTamper {
				n++
			}
		}
		return n
	}
	plug.Flip("1", true)

	p.roomEvent(room.ID, "check_out") // off in an hour here, two minutes in a hotel
	p.sweep(ctx)
	if n := alarms(); n != 0 {
		t.Fatalf("%d alarms for a room whose guest just left", n)
	}
	// Two check-outs in a row count once; cancelled, the room is watched again.
	p.roomEvent(room.ID, "check_out")
	p.mu.Lock()
	p.cancelOff(room.ID)
	left := len(p.goingOff)
	p.mu.Unlock()
	if left != 0 {
		t.Fatal("a cancelled switch-off still hides the room")
	}

	// The moment between a cleaning allowance ending and the power going off.
	p.mu.Lock()
	p.goingOff[room.ID]++
	p.mu.Unlock()
	p.sweep(ctx)
	if n := alarms(); n != 0 {
		t.Fatalf("%d alarms while cleaning power was being switched off", n)
	}
	p.mu.Lock()
	p.offDone(room.ID)
	p.mu.Unlock()

	// Cleaning starts while the sweep is busy with the devices: its list of
	// rooms being cleaned is from before.
	p.beforeCheck = func() {
		if _, err := h.StartCleaning(ctx, room.ID, hotel.Actor{Name: "Bisi"}, time.Hour); err != nil {
			t.Error(err)
		}
	}
	p.sweep(ctx)
	p.beforeCheck = nil
	if n := alarms(); n != 0 {
		t.Fatalf("%d alarms for a room where cleaning had just started", n)
	}
	list, err := h.RunningAllowances(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if _, err := h.EndAllowance(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}

	p.sweep(ctx) // really left on
	p.sweep(ctx)
	if n := alarms(); n != 1 {
		t.Fatalf("power left on: %d alarms, want 1", n)
	}
}
