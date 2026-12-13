package hotel

import (
	"context"
	"hms/internal/store"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestRoomPrivacyAndParking(t *testing.T) {
	ctx := context.Background()
	h, c, rooms, worker, _, desk, _, _ := hkSetup(t)
	rid := rooms[0].ID
	b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rid, Guest: Guest{Name: "Tola", Phone: "08031234567"}, CheckIn: h.Today(), CheckOut: "2026-12-14", CheckInNow: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := h.AssignRooms(ctx, h.Today(), []int64{rid}, worker.ID, desk)
	if err != nil {
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(h.SetDND(ctx, rid, true))
	check(h.AddRoomNote(ctx, rid, "Extra pillows", desk))
	if _, err := h.StartHKTask(ctx, tasks[0].ID, worker, false); err == nil {
		t.Fatal("DND ignored")
	}
	if _, err := h.SetHousekeeping(ctx, rid, "clean", ""); err == nil {
		t.Fatal("DND ignored from board")
	}
	task, err := h.HKTask(ctx, tasks[0].ID)
	check(err)
	if !task.DND {
		t.Fatal("missing DND")
	}
	check(h.Park(ctx, "ABC-123", "Blue Honda", b.Ref, "", desk))
	if h.Park(ctx, "abc123", "Honda", b.Ref, "", desk) == nil {
		t.Fatal("duplicate")
	}
	cars, err := h.Parking(ctx, "abc 123")
	check(err)
	if len(cars) != 1 || cars[0].Guest != "Tola" {
		t.Fatal(cars)
	}
	check(h.LeaveParking(ctx, cars[0].ID, desk))
	rows, seq, err := h.Snapshot(ctx)
	check(err)
	target := newTestHotel(t, c)
	check(target.Restore(ctx, rows, seq))
	cars, err = target.Parking(ctx, "Tola")
	check(err)
	notes, err := target.RoomNotes(ctx, rid)
	check(err)
	board, err := target.RoomBoard(ctx)
	check(err)
	if len(cars) != 1 || cars[0].ReleasedBy != desk.Name || len(notes) != 1 || notes[0].Author != desk.Name || !board[0].DND {
		t.Fatal(cars, notes, board)
	}
	_, err = h.CheckOut(ctx, b.Ref, true)
	check(err)
	board, err = h.RoomBoard(ctx)
	check(err)
	if board[0].DND {
		t.Fatal("checkout kept DND")
	}
}
func TestRoomLogUpgrade(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before := fstest.MapFS{}
	all, _ := fs.Sub(migrationsFS, "migrations")
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0030" {
			b, _ := fs.ReadFile(all, n)
			before[n] = &fstest.MapFile{Data: b}
		}
	}
	if err := store.Migrate(db, before); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"INSERT INTO room_types(id,name,rate_kobo,updated_at) VALUES (1,'Suite',100,'x')", "INSERT INTO rooms(number,room_type_id,updated_at) VALUES('101',1,'x')"} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(db, all); err != nil {
		t.Fatal(err)
	}
	var dnd bool
	if err := db.QueryRow("SELECT dnd FROM rooms WHERE number='101'").Scan(&dnd); err != nil || dnd {
		t.Fatal(err, dnd)
	}
}

// Visitors' cars (no booking) can be logged, found, released and restored.
func TestVisitorParking(t *testing.T) {
	ctx := context.Background()
	h, c, _, _, _, desk, _, _ := hkSetup(t)
	if h.Park(ctx, "KJA 555 XY", "Black Lexus", "", "", desk) == nil {
		t.Fatal("a car needs a booking code or a visitor's name")
	}
	if err := h.Park(ctx, "KJA 555 XY", "Black Lexus", "", "Mr Okon (meeting)", desk); err != nil {
		t.Fatal(err)
	}
	cars, err := h.Parking(ctx, "")
	if err != nil || len(cars) != 1 || cars[0].Visitor != "Mr Okon (meeting)" || cars[0].Ref != "" || cars[0].Plate != "KJA555XY" {
		t.Fatal(cars, err)
	}
	if found, _ := h.Parking(ctx, "okon"); len(found) != 1 {
		t.Fatal("visitor not found by name")
	}
	if err := h.LeaveParking(ctx, cars[0].ID, desk); err != nil {
		t.Fatal(err)
	}
	rows, seq, err := h.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target := newTestHotel(t, c)
	if err := target.Restore(ctx, rows, seq); err != nil {
		t.Fatal(err)
	}
	if again, err := target.Parking(ctx, "KJA555"); err != nil || len(again) != 1 || again[0].Visitor != "Mr Okon (meeting)" || again[0].Out == "" {
		t.Fatal(again, err)
	}
}
