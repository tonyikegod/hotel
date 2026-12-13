package hotel

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestGuestRegistration(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)} // 10:00 in Lagos
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)

	// By default nothing is required, so existing check-ins keep working.
	b1, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-14", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}

	// The hotel makes ID and address compulsory.
	req, err := h.SetRequiredRegistration(ctx, []string{"address", "id_number", "id_type", "nationality"})
	if err != nil || strings.Join(req, ",") != "id_type,id_number,nationality,address" {
		t.Fatalf("required: %v %v", req, err)
	}
	if _, err := h.SetRequiredRegistration(ctx, []string{"shoe_size"}); CodeOf(err) != "invalid" {
		t.Fatalf("unknown field accepted: %v", err)
	}

	// Check-in is refused and says exactly what is missing.
	_, err = h.CheckIn(ctx, b1.Ref)
	if CodeOf(err) != "registration_incomplete" || !strings.Contains(err.Error(), "ID type, ID number, Nationality, Home address") {
		t.Fatalf("check-in without details: %v", err)
	}
	if b, _ := h.GetBooking(ctx, b1.Ref); b.Status != "confirmed" {
		t.Fatalf("booking changed after a refused check-in: %s", b.Status)
	}

	// Bad details are refused; good ones are tidied.
	if _, err := h.SaveRegistration(ctx, b1.Ref, Registration{GuestDetails: GuestDetails{IDType: "library_card"}}); CodeOf(err) != "invalid" {
		t.Fatalf("bad ID type accepted: %v", err)
	}
	if _, err := h.SaveRegistration(ctx, b1.Ref, Registration{GuestDetails: GuestDetails{IDNumber: "A1"}}); CodeOf(err) != "invalid" {
		t.Fatalf("ID number without a type accepted: %v", err)
	}
	if _, err := h.SaveRegistration(ctx, b1.Ref, Registration{StayDetails: StayDetails{Adults: 30}}); CodeOf(err) != "invalid" {
		t.Fatalf("30 adults accepted: %v", err)
	}
	reg := Registration{
		GuestDetails: GuestDetails{IDType: "NIN", IDNumber: " 123 4567 8901 ", Nationality: "Nigerian",
			Address: "12 Allen Avenue,\n  Ikeja,  Lagos", Company: "Zenith Ltd"},
		StayDetails: StayDetails{Purpose: "Business", ArrivingFrom: "Abuja", GoingTo: "Ibadan",
			VehiclePlate: "kja 123 xy", Children: 2},
	}
	saved, err := h.SaveRegistration(ctx, b1.Ref, reg)
	if err != nil {
		t.Fatal(err)
	}
	if saved.IDType != "nin" || saved.IDNumber != "123 4567 8901" || saved.Address != "12 Allen Avenue, Ikeja, Lagos" ||
		saved.VehiclePlate != "KJA 123 XY" || saved.Adults != 1 || saved.Children != 2 {
		t.Fatalf("tidied: %+v", saved)
	}
	if got, _ := h.GetRegistration(ctx, b1.Ref); got != saved {
		t.Fatalf("read back:\n got %+v\nwant %+v", got, saved)
	}
	c.advance(30 * time.Minute)
	if _, err := h.CheckIn(ctx, b1.Ref); err != nil {
		t.Fatalf("check-in with details: %v", err)
	}

	// Walk-in: refused without details, accepted with them.
	walkIn := DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Bola Ade", Phone: "08030000000"}, CheckInNow: true}
	if _, err := h.CreateDeskBooking(ctx, walkIn); CodeOf(err) != "registration_incomplete" {
		t.Fatalf("walk-in without details: %v", err)
	}
	if free, _ := h.FreeRooms(ctx, "2026-12-12", "2026-12-13"); len(free) != 2 {
		t.Fatalf("refused walk-in still took a room: %d free", len(free))
	}
	walkIn.Registration = &Registration{GuestDetails: GuestDetails{IDType: "passport", IDNumber: "b0012345",
		Nationality: "Ghanaian", Address: "4 Ring Road, Accra"}, StayDetails: StayDetails{Adults: 2}}
	c.advance(time.Hour)
	b2, err := h.CreateDeskBooking(ctx, walkIn)
	if err != nil || b2.Status != "checked_in" {
		t.Fatalf("walk-in with details: %v %+v", err, b2)
	}
	if got, _ := h.GetRegistration(ctx, b2.Ref); got.IDNumber != "B0012345" || got.Adults != 2 {
		t.Fatalf("walk-in registration: %+v", got)
	}

	// A booking that never arrived and one for next week are not in the register.
	h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-19", CheckOut: "2026-12-20", Guest: guest})

	// The register lists arrivals in the order they were checked in.
	if _, err := h.Register(ctx, "2026-12-12", "2026-12-01"); CodeOf(err) != "invalid" {
		t.Fatalf("backwards range accepted: %v", err)
	}
	if _, err := h.Register(ctx, "2026-01-01", "2026-12-31"); CodeOf(err) != "invalid" {
		t.Fatalf("a whole year accepted: %v", err)
	}
	list, err := h.Register(ctx, "2026-12-12", "2026-12-12")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Ref != b1.Ref || list[1].Ref != b2.Ref {
		t.Fatalf("register: %+v", list)
	}
	if list[0].CheckedInAt != "2026-12-12T09:30:00Z" || list[0].Nationality != "Nigerian" || list[0].RoomNumber != "101" ||
		list[1].IDType != "passport" || list[1].GuestName != "Bola Ade" {
		t.Fatalf("register lines: %+v", list)
	}
	if empty, _ := h.Register(ctx, "2026-12-13", "2026-12-18"); len(empty) != 0 {
		t.Fatalf("register for days with no arrivals: %+v", empty)
	}

	// The VPS copy gets every detail, so a replaced PC keeps the register.
	dst := newTestHotel(t, c)
	changes, err := h.ChangesAfter(ctx, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	copied, err := dst.Register(ctx, "2026-12-12", "2026-12-12")
	if err != nil || len(copied) != 2 || copied[0] != list[0] || copied[1] != list[1] {
		t.Fatalf("replica register: %v\n got %+v\nwant %+v", err, copied, list)
	}
}

func TestRoomNumberOrder(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"9", "10", true}, {"10", "9", false}, {"101", "102", true}, {"A2", "A10", false}, {"B1", "A1", false}} {
		if naturalLess(c.a, c.b) != c.less {
			t.Errorf("naturalLess(%q, %q) should be %v", c.a, c.b, c.less)
		}
	}
}
