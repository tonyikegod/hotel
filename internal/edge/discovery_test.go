package edge

import (
	"context"
	"hms/internal/hotel"
	"hms/internal/tuya"
	"path/filepath"
	"testing"
)

func TestPowerDiscovery(t *testing.T) {
	ctx := context.Background()
	h, err := hotel.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	f, err := tuya.StartFake("fixture", "0123456789abcdef", "3.5")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := newPower(&Server{Hotel: h, cfg: Config{TuyaPort: f.Port}}, 0, 0)
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "double"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.SaveRoom(ctx, hotel.Room{Number: "102", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	a := tuya.Announcement{ID: "fixture", Name: "Room 102 lights", IP: "192.168.2.7", Version: "3.5"}
	p.hear(ctx, a)
	list, err := p.Discovered(ctx)
	if err != nil || len(list) != 1 || list[0].RoomID == nil || *list[0].RoomID != r.ID {
		t.Fatal(list, err)
	}
	d := list[0]
	d.LocalKey = "0123456789abcdef"
	d.SwitchDP = "2"
	if _, err := h.SavePowerDevice(ctx, d); err != nil {
		t.Fatal(err)
	}
	a.IP = "127.0.0.1"
	p.hear(ctx, a)
	if list, err := p.Discovered(ctx); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	saved, err := h.ListPowerDevices(ctx)
	if err != nil || len(saved) != 1 || saved[0].IP != a.IP || saved[0].LocalKey != "" || saved[0].SwitchDP != "2" || *saved[0].RoomID != r.ID {
		t.Fatal(saved, err)
	}
}
