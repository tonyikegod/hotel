package hotel

import (
	"context"
	"testing"
	"time"
)

func TestPhoneKey(t *testing.T) {
	for in, want := range map[string]string{
		"08031234567": "8031234567", "+2348031234567": "8031234567", "234-803-123-4567": "8031234567",
		"(0803) 123 4567": "8031234567", "+44 7700 900123": "7700900123", "": "", "12345": "12345",
	} {
		if got := phoneKey(in); got != want {
			t.Errorf("phoneKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSearchDigits(t *testing.T) {
	for in, want := range map[string]string{
		"0803": "803", "0803 12": "80312", "+234 803 12": "80312", "2348031234567": "8031234567",
		"08031234567": "8031234567", "803": "803", "ngozi": "",
	} {
		if got := searchDigits(in); got != want {
			t.Errorf("searchDigits(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuestProfiles(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102", "103")
	rooms, _ := h.ListRooms(ctx)
	by := Actor{Name: "Amaka"}
	ngozi := Guest{Name: "Ngozi Eze", Phone: "0803 123 4567"}

	first, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-11-02", CheckOut: "2026-11-04", Guest: ngozi, CheckInNow: true,
		Registration: &Registration{GuestDetails: GuestDetails{IDType: "nin", IDNumber: "12345678901", Nationality: "Nigerian"}}})
	h.AddFolioLine(ctx, first.Ref, FolioLine{Kind: "payment", Method: "cash", AmountKobo: 50_000_00}, by)
	h.CheckOut(ctx, first.Ref, false)

	// The desk finds her by phone typed another way, and books her again.
	found, err := h.SearchGuests(ctx, "+234 803 123 4567", 10)
	if err != nil || len(found) != 1 || found[0].ID != first.GuestID || found[0].Stays != 1 || found[0].PaidKobo != 50_000_00 {
		t.Fatalf("search by phone: %v %+v", err, found)
	}
	second, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Ngozi Eze", Phone: "+2348031234567", Email: "ngozi@example.com"}, GuestID: first.GuestID})
	if err != nil || second.GuestID != first.GuestID {
		t.Fatalf("returning guest booking: %v %+v", err, second)
	}
	// Her ID, kept on her profile, is already on the new booking.
	if reg, _ := h.GetRegistration(ctx, second.Ref); reg.IDNumber != "12345678901" {
		t.Fatalf("returning guest's ID: %+v", reg)
	}

	// Other ways to find her: name, ID number, email.
	for _, q := range []string{"ngozi", "12345678901", "ngozi@example", "eze"} {
		if g, _ := h.SearchGuests(ctx, q, 10); len(g) != 1 || g[0].Stays != 2 || g[0].LastStay != "2026-12-12" {
			t.Fatalf("search %q: %+v", q, g)
		}
	}

	// Someone books her as a new guest by mistake: a duplicate with the same phone.
	dup, _ := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21",
		Guest: Guest{Name: "Ngozi E.", Phone: "08031234567"}})
	h.UpdateGuest(ctx, dup.GuestID, Guest{Name: "Ngozi E.", Phone: "08031234567"}, GuestDetails{Address: "5 Marina Road, Lagos"}, "Prefers a quiet room")
	p, err := h.GuestProfile(ctx, first.GuestID)
	if err != nil || len(p.Bookings) != 2 || len(p.Duplicates) != 1 || p.Duplicates[0].ID != dup.GuestID || p.Details.IDNumber != "12345678901" {
		t.Fatalf("profile: %v %+v", err, p)
	}

	// Merging: bookings move, gaps are filled, notes are kept, nothing is deleted.
	if _, err := h.MergeGuests(ctx, first.GuestID, first.GuestID); CodeOf(err) != "invalid" {
		t.Fatalf("merge with itself: %v", err)
	}
	moved, err := h.MergeGuests(ctx, first.GuestID, dup.GuestID)
	if err != nil || moved != 1 {
		t.Fatalf("merge: %v %d", err, moved)
	}
	p, _ = h.GuestProfile(ctx, first.GuestID)
	if len(p.Bookings) != 3 || p.Name != "Ngozi Eze" || p.Details.Address != "5 Marina Road, Lagos" || p.Notes != "Prefers a quiet room" ||
		len(p.Duplicates) != 0 || p.Stays != 3 {
		t.Fatalf("after merge: %+v", p)
	}
	if b, _ := h.GetBooking(ctx, dup.Ref); b.GuestID != first.GuestID {
		t.Fatalf("booking not moved: %+v", b)
	}
	// The merged record leads to the kept one, is hidden from search, and can't be booked or merged again.
	if p2, _ := h.GuestProfile(ctx, dup.GuestID); p2.ID != first.GuestID {
		t.Fatalf("merged profile: %+v", p2)
	}
	if g, _ := h.SearchGuests(ctx, "0803", 10); len(g) != 1 {
		t.Fatalf("merged guest still in search: %+v", g)
	}
	if _, err := h.MergeGuests(ctx, first.GuestID, dup.GuestID); CodeOf(err) != "invalid" {
		t.Fatalf("merged twice: %v", err)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[2].ID, CheckIn: "2026-12-25", CheckOut: "2026-12-26", Guest: ngozi, GuestID: dup.GuestID}); CodeOf(err) != "invalid" {
		t.Fatalf("booked a merged guest: %v", err)
	}

	// Editing checks the details.
	if err := h.UpdateGuest(ctx, first.GuestID, Guest{Name: ""}, GuestDetails{}, ""); CodeOf(err) != "invalid" {
		t.Fatalf("empty name accepted: %v", err)
	}
	if err := h.UpdateGuest(ctx, 999, Guest{Name: "X", Phone: "1"}, GuestDetails{}, ""); err != ErrNotFound {
		t.Fatalf("unknown guest: %v", err)
	}
	if recent, _ := h.SearchGuests(ctx, "", 10); len(recent) != 1 {
		t.Fatalf("recent guests: %+v", recent)
	}

	// The VPS copy has the profile, the notes and the merge.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	if rp, err := dst.GuestProfile(ctx, dup.GuestID); err != nil || rp.ID != first.GuestID || len(rp.Bookings) != 3 || rp.Notes == "" {
		t.Fatalf("replica profile: %v %+v", err, rp)
	}
}

// A returning guest booked with only an email keeps the phone number on file,
// and must still be found by it.
func TestReturningGuestWithoutPhoneStaysFindable(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101", "102")
	rooms, _ := h.ListRooms(ctx)
	first, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-12", CheckOut: "2026-12-13",
		Guest: Guest{Name: "Tunde Bakare", Phone: "0803 222 3333"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[1].ID, CheckIn: "2026-12-20", CheckOut: "2026-12-21",
		Guest: Guest{Name: "Tunde Bakare", Email: "tunde@example.com"}, GuestID: first.GuestID}); err != nil {
		t.Fatal(err)
	}
	found, _ := h.SearchGuests(ctx, "0803 222", 10)
	if len(found) != 1 || found[0].Phone != "0803 222 3333" || found[0].Email != "tunde@example.com" || found[0].Stays != 2 {
		t.Fatalf("returning guest without a phone: %+v", found)
	}
}
