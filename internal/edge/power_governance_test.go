package edge

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

func TestBookingPowerReconciliationAndOverrideExpiry(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "power.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	plug, err := tuya.StartFake("room-1", "0123456789abcdef", "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	p := newPower(&Server{Hotel: h, log: slog.Default(), cfg: Config{TuyaPort: plug.Port}}, time.Minute, time.Minute)
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Standard", RateKobo: 1000000})
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "AC", DeviceID: "room-1", LocalKey: "0123456789abcdef", IP: "127.0.0.1", RoomID: &r.ID, Auto: true, Kind: "ac"})
	if err != nil {
		t.Fatal(err)
	}
	// A future reservation must not energize a room.
	_, err = h.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: r.ID, CheckIn: "2027-01-03", CheckOut: "2027-01-04", Guest: hotel.Guest{Name: "Future Guest", Phone: "08000000000"}})
	if err != nil {
		t.Fatal(err)
	}
	plug.Flip("1", true)
	p.sweep(ctx)
	if plug.On("1") {
		t.Fatal("vacant room with future booking remained on")
	}
	// Manual override is reported, survives a new controller instance and expires.
	if err := p.Switch(ctx, d.ID, true, hotel.Actor{Name: "Manager"}, "maintenance inspection", 0); err != nil {
		t.Fatal(err)
	}
	p = newPower(p.s, time.Minute, time.Minute)
	p.sweep(ctx)
	if !plug.On("1") {
		t.Fatal("active override was lost")
	}
	events, err := h.EventsAfter(ctx, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.Kind == hotel.EventPowerOverride && strings.Contains(e.Details, "Manager") && strings.Contains(e.Details, "maintenance inspection") {
			found = true
		}
	}
	if !found {
		t.Fatal("override not reported")
	}
	now = now.Add(hotel.ManualPowerDuration + time.Second)
	p.healthSweep(ctx)
	if plug.On("1") {
		t.Fatal("expired override left vacant room on")
	}
	// A missed check-in event (e.g. restart) must restore power from the database.
	b, err := h.CreateDeskBooking(ctx, hotel.DeskBooking{RoomID: r.ID, CheckIn: "2027-01-02", CheckOut: "2027-01-03", Guest: hotel.Guest{Name: "Current Guest", Phone: "08000000001"}, CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	p.sweep(ctx)
	if !plug.On("1") {
		t.Fatal("occupied room remained off")
	}
	plug.Flip("1", false)
	p.healthSweep(ctx)
	if !plug.On("1") {
		t.Fatal("occupied room did not recover from unexpected outage")
	}
	// A stale checkout event cannot power off the current guest.
	p.roomEvent(r.ID, "check_out")
	if !plug.On("1") {
		t.Fatal("stale checkout cut occupied power")
	}
	if _, err := h.CheckOut(ctx, b.Ref, true); err != nil {
		t.Fatal(err)
	}
	p.sweep(ctx)
	if plug.On("1") {
		t.Fatal("vacant room not corrected after missed checkout")
	}
}
