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

func TestPowerHealthSweepReadsWithoutSwitching(t *testing.T) {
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
	d, err := h.SavePowerDevice(ctx, hotel.PowerDevice{Name: "Breaker", DeviceID: "plug1", LocalKey: key,
		IP: "127.0.0.1", Version: "3.5", SwitchDP: "1"})
	if err != nil {
		t.Fatal(err)
	}
	plug.Flip("1", true)
	p.healthSweep(ctx)
	current, err := h.PowerDeviceWithKey(ctx, d.ID)
	if err != nil || current.State != "on" || current.FailCount != 0 || current.LastSeen == "" {
		t.Fatalf("unexpected power observation: %s, %v", current.State, err)
	}
	plug.Flip("1", false)
	p.healthSweep(ctx)
	current, err = h.PowerDeviceWithKey(ctx, d.ID)
	if err != nil || current.State != "off" || current.FailCount != 0 {
		t.Fatalf("changed state not observed: %s, %v", current.State, err)
	}
}
