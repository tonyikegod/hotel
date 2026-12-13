package hotel

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestEnergyMeter(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 1, 22, 50, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	seed(t, h, "101")
	room := int64(1)
	d, err := h.SavePowerDevice(ctx, PowerDevice{Name: "plug", RoomID: &room, DeviceID: "demo", LocalKey: "0123456789abcdef", Version: "3.4"})
	if err != nil {
		t.Fatal(err)
	}
	sample := func() {
		t.Helper()
		if err := h.RecordEnergy(ctx, d, map[string]any{"18": 5000., "19": 12000., "20": 2400.}); err != nil {
			t.Fatal(err)
		}
	}
	sample()
	c.advance(20 * time.Minute)
	sample()
	sample()
	c.advance(time.Hour)
	sample()
	for _, day := range []string{"2026-12-01", "2026-12-02"} {
		list, err := h.Energy(ctx, day)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		l := list[0]
		if *l.Watts != 1200 || *l.Amps != 5 || *l.Volts != 240 || *l.KWh < .19999 || *l.KWh > .20001 {
			t.Fatal(day, l)
		}
	}
}
func TestEnergyUpgrade(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "test.db")
	h, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	seed(t, h, "102")
	if _, err := h.db.Exec(`DROP TABLE room_energy; DELETE FROM schema_migrations WHERE name LIKE '%room_energy.sql'`); err != nil {
		t.Fatal(err)
	}
	h.Close()
	h, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if list, err := h.Energy(ctx, ""); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	if rooms, err := h.ListRooms(ctx); err != nil || len(rooms) != 1 || rooms[0].Number != "102" {
		t.Fatal(rooms, err)
	}
}
