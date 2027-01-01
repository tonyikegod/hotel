package edge

import (
	"context"
	"hms/internal/hotel"
	"hms/internal/tuya"
	"sort"
	"sync"
	"time"
)

type heardDevice struct {
	tuya.Announcement
	at time.Time
}
type discovery struct {
	mu    sync.Mutex
	heard map[string]heardDevice
}

// Keep a short, bounded list on the hotel PC. Known devices must answer a
// status check using the saved key before their address can change.
func (p *power) hear(ctx context.Context, a tuya.Announcement) {
	d := &p.discovery
	d.mu.Lock()
	if d.heard == nil {
		d.heard = make(map[string]heardDevice)
	}
	if prev, ok := d.heard[a.ID]; ok {
		if prev.IP == a.IP && time.Since(prev.at) < time.Minute {
			d.mu.Unlock()
			return
		}
	} else if len(d.heard) >= 512 {
		for id, rec := range d.heard {
			if time.Since(rec.at) > 5*time.Minute {
				delete(d.heard, id)
			}
		}
		if len(d.heard) >= 512 {
			d.mu.Unlock()
			return
		}
	}
	d.heard[a.ID] = heardDevice{a, time.Now()}
	d.mu.Unlock()
	list, err := p.s.Hotel.ListPowerDevices(ctx)
	if err != nil {
		return
	}
	for _, saved := range list {
		if saved.DeviceID == a.ID {
			p.turns.forget(saved.ID) // it is on the network again
		}
		if saved.DeviceID != a.ID || saved.IP == a.IP || saved.Version != a.Version || !saved.HasKey {
			continue
		}
		old, err := p.s.Hotel.PowerDeviceWithKey(ctx, saved.ID)
		if err != nil || old.DeviceID != a.ID {
			return
		}
		dev := device(old, p.s.cfg.TuyaPort)
		dev.IP = a.IP
		if _, err := dev.Status(ctx); err != nil {
			return
		}
		if p.s.Hotel.RefreshPowerIP(ctx, old, a.IP) == nil {
			p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_address_changed", old.Name, a.IP)
		}
	}
}
func (p *power) listen(ctx context.Context, port int) {
	if err := tuya.Listen(ctx, port, func(a tuya.Announcement) { p.hear(ctx, a) }); err != nil {
		p.s.log.Warn("Tuya discovery unavailable", "port", port, "err", err)
	}
}
func (p *power) Discovered(ctx context.Context) ([]hotel.PowerDevice, error) {
	list, err := p.s.Hotel.ListPowerDevices(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, item := range list {
		known[item.DeviceID] = true
	}
	rooms, err := p.s.Hotel.ListRooms(ctx)
	if err != nil {
		return nil, err
	}
	d := &p.discovery
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []hotel.PowerDevice{}
	for id, rec := range d.heard {
		if known[id] || time.Since(rec.at) > 5*time.Minute {
			continue
		}
		out = append(out, hotel.PowerDevice{Name: rec.Name, DeviceID: id, IP: rec.IP, Version: rec.Version, RoomID: hotel.MatchPowerRoom(rooms, rec.Name)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out, nil
}
