package e2e

import (
	"context"
	"hms/internal/hotel"
	"strings"
	"testing"
)

func TestEdgeEnergyOwner(t *testing.T) {
	ts, _ := startCloud(t)
	code := signup(t, ts.URL, "energy-demo", "edge")
	pc := startEdge(t, t.TempDir(), ts.URL, code)
	h := pc.srv.Hotel
	ctx := context.Background()
	rt, err := h.SaveRoomType(ctx, hotel.RoomType{Name: "Deluxe"})
	if err != nil {
		t.Fatal(err)
	}
	room, err := h.SaveRoom(ctx, hotel.Room{Number: "101", RoomTypeID: rt.ID, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	d, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "Plug", DeviceID: "demo-meter", Version: "3.4", RoomID: &room.ID, LocalKey: "0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.RecordEnergy(ctx, d, map[string]any{"19": float64(12000)}); err != nil {
		t.Fatal(err)
	}
	desk := login(t, pc.http.URL, "admin", "admin-password")
	data := desk.must("GET", "/api/v1/power/energy", nil)["raw"].(string)
	if !strings.Contains(data, `"watts":1200`) || strings.Contains(data, "abcdef") {
		t.Fatal(data)
	}
	owner := ownerLogin(t, ts.URL, "energy-demo")
	eventually(t, "energy replicated", func() bool { return data == owner.must("GET", "/owner/api/energy", nil)["raw"] })
}
