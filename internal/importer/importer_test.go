package importer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

func init() { auth.Iterations = 1000 }

func loadFixture(t *testing.T) *Dump {
	t.Helper()
	f, err := os.Open("testdata/old_hotel.sql")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d, err := ParseDump(f)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestParseDump(t *testing.T) {
	d := loadFixture(t)
	g := d.Tables["guests"]
	if len(g.Rows) != 3 || *g.Rows[0]["first_name"] != `Chidi "CJ"` || *g.Rows[1]["last_name"] != "O'Brien" || g.Rows[1]["email"] != nil {
		t.Fatalf("guests: %+v", g.Rows)
	}
	rt := d.Tables["room_types"]
	if *rt.Rows[0]["description"] != "Queen bed, AC; Wi-Fi (fast)" || *rt.Rows[1]["description"] != "King bed\nCity view" {
		t.Fatalf("escapes: %q", *rt.Rows[1]["description"])
	}
	if len(d.Tables["bookings"].Rows) != 5 || len(d.Tables["users"].Rows) != 6 {
		t.Fatal("row counts")
	}
	if money("40000.50") != 4000050 || money("12.345") != 1235 || money("-5") != -500 {
		t.Fatal("money parsing")
	}
}

func TestImportOldHotel(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "hotel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Now = func() time.Time { return time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC) }
	h.CreateStaff(ctx, "admin", "first-admin-pw", "admin")

	d := loadFixture(t)
	dry, err := Run(ctx, h, d, true)
	if err != nil || dry.Counts["bookings"] != 4 {
		t.Fatalf("dry run: %v %+v", err, dry.Counts)
	}
	if rts, _ := h.ListRoomTypes(ctx, false); len(rts) != 0 {
		t.Fatal("dry run wrote data")
	}

	res, err := Run(ctx, h, d, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("counts %v\nwarnings:\n  %s", res.Counts, strings.Join(res.Warnings, "\n  "))

	rooms, _ := h.ListRooms(ctx)
	if len(rooms) != 5 {
		t.Fatalf("rooms: %d (orphan room 999 should be skipped)", len(rooms))
	}
	byNum := map[string]hotel.Room{}
	for _, r := range rooms {
		byNum[r.Number] = r
	}
	if byNum["102"].HKStatus != "dirty" || byNum["202"].HKStatus != "out_of_order" || byNum["201"].HKStatus != "clean" {
		t.Fatalf("housekeeping: %+v", byNum)
	}

	// Chidi: room 100,000 + bar 7,500 + laundry 4,500 - discount 2,000 - paid 60,000 = 50,000 owed.
	f, err := h.Folio(ctx, "BK-1A2B3C4D")
	if err != nil {
		t.Fatal(err)
	}
	if f.Booking.Status != "checked_in" || f.Booking.Guest.Name != `Chidi "CJ" Okafor` || f.BalanceKobo != 50_000_00 {
		t.Fatalf("Chidi's bill: status %s balance %d lines %+v", f.Booking.Status, f.BalanceKobo, f.Lines)
	}
	// Registration details: ID from the guest, or from the booking when the
	// guest had none; party size, purpose and the car from the parking register.
	regs := map[string]hotel.Registration{}
	for _, ref := range []string{"BK-1A2B3C4D", "BK-5E6F7A8B", "BK-9C0D1E2F"} {
		if regs[ref], err = h.GetRegistration(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]hotel.Registration{
		"BK-1A2B3C4D": {GuestDetails: hotel.GuestDetails{IDType: "nin", IDNumber: "12345678901", Nationality: "Nigerian",
			Address: "12 Allen Avenue, Ikeja, Lagos"}, StayDetails: hotel.StayDetails{Purpose: "Business",
			VehiclePlate: "KJA 123 XY", Adults: 2, Children: 1}},
		"BK-5E6F7A8B": {GuestDetails: hotel.GuestDetails{IDType: "passport", IDNumber: "PA1234567", Nationality: "Irish"},
			StayDetails: hotel.StayDetails{Purpose: "Holiday", Adults: 1}},
		"BK-9C0D1E2F": {GuestDetails: hotel.GuestDetails{IDType: "drivers_licence", IDNumber: "LAG-123-AB"},
			StayDetails: hotel.StayDetails{Purpose: "Wedding", Adults: 1}},
	}
	for ref, w := range want {
		if regs[ref] != w {
			t.Errorf("%s registration:\n got %+v\nwant %+v", ref, regs[ref], w)
		}
	}
	// Website booking with a pending payment: no payment imported.
	f, _ = h.Folio(ctx, "BK-5E6F7A8B")
	if f.Booking.Source != "online" || f.PaymentsKobo != 0 || f.Booking.Status != "confirmed" {
		t.Fatalf("online booking: %+v", f)
	}
	// Duplicate ref renamed; unknown guest; zero-night stay fixed.
	f, err = h.Folio(ctx, "BK-OLD14")
	if err != nil || f.Booking.Guest.Name != "Unknown guest (imported)" || f.Booking.CheckOut != "2026-12-29" {
		t.Fatalf("messy booking: %v %+v", err, f.Booking)
	}

	stock, _ := h.ListStock(ctx)
	if len(stock) != 4 || stock[2].Name != "Star lager" || stock[2].OnHand != 47 || stock[3].Name != "Star lager (3)" {
		t.Fatalf("stock: %+v", stock)
	}
	menu, _ := h.ListMenu(ctx, 0, false)
	outlets, _ := h.ListOutlets(ctx)
	if len(menu) != 3 || len(outlets) != 2 {
		t.Fatalf("menu %d outlets %d", len(menu), len(outlets))
	}

	roles := map[string]string{}
	for _, l := range res.Logins {
		roles[l.Username] = l.Role
	}
	if roles["amaka"] != "frontdesk" || roles["joy"] != "housekeeping" || roles["emeka"] != "pos" || roles["chef"] != "kitchen" {
		t.Fatalf("staff roles: %v", roles)
	}
	if _, ok := roles["gone"]; ok {
		t.Fatal("inactive user imported")
	}
	if _, ok := roles["admin"]; ok {
		t.Fatal("old admin should clash with the existing admin, not replace it")
	}
	// Printed passwords work once, and must be replaced at first login.
	for _, l := range res.Logins {
		st, err := h.CheckStaff(ctx, l.Username, l.Password)
		if err != nil || !st.MustChangePassword {
			t.Fatalf("imported login %s: %v %+v", l.Username, err, st)
		}
	}

	// Everything is in the change log for the VPS copy.
	changes, _ := h.ChangesAfter(ctx, 0, 10000)
	if len(changes) < 30 {
		t.Fatalf("change log has only %d entries", len(changes))
	}
	if _, err := Run(ctx, h, d, false); err == nil {
		t.Fatal("second import should be refused")
	}
}
