package edge

import (
	"context"
	"time"

	"hms/internal/hotel"
)

// Room all-off, switching several devices together, and daily schedules
// (T32). Devices are always switched one at a time (rule 13 at the hotel).

// RoomOff switches off every device in a room, automatic or not.
func (p *power) RoomOff(ctx context.Context, roomID int64, by hotel.Actor, reason string) ([]hotel.PowerResult, error) {
	list, err := p.s.Hotel.RoomPowerDevices(ctx, roomID)
	if err != nil {
		return nil, err
	}
	return p.switchEach(ctx, list, false, by, reason), nil
}

// Bulk switches the chosen devices on or off together.
func (p *power) Bulk(ctx context.Context, ids []int64, on bool, by hotel.Actor, reason string) ([]hotel.PowerResult, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return nil, &hotel.Error{Code: "invalid", Msg: "choose between 1 and 200 devices"}
	}
	var list []hotel.PowerDevice
	for _, id := range ids {
		d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return p.switchEach(ctx, list, on, by, reason), nil
}

func (p *power) switchEach(ctx context.Context, list []hotel.PowerDevice, on bool, by hotel.Actor, reason string) []hotel.PowerResult {
	out := make([]hotel.PowerResult, 0, len(list))
	for _, d := range list {
		r := hotel.PowerResult{DeviceID: d.ID, Name: d.Name, OK: true}
		if err := p.Switch(ctx, d.ID, on, by, reason); err != nil {
			r.OK, r.Error = false, err.Error()
		}
		out = append(out, r)
	}
	return out
}

// scheduleLoop makes the switches the daily schedules ask for, from one
// goroutine.
func (p *power) scheduleLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		p.runSchedules(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (p *power) runSchedules(ctx context.Context) {
	acts, err := p.s.Hotel.DueScheduleActions(ctx)
	if err != nil {
		return
	}
	for _, a := range acts {
		d, err := p.s.Hotel.PowerDeviceWithKey(ctx, a.DeviceID)
		if err != nil {
			continue
		}
		state := map[bool]string{true: "on", false: "off"}[a.On]
		p.opMu.Lock()
		d, err = p.s.Hotel.PowerDeviceWithKey(ctx, a.DeviceID)
		if err != nil {
			p.opMu.Unlock()
			continue
		}
		settings, settingsErr := p.s.Hotel.PowerSettings(ctx)
		if settingsErr != nil {
			p.opMu.Unlock()
			continue
		}
		if p.s.Hotel.ActivePowerOverride(d) || (d.Auto && d.RoomID != nil && settings.AutoCorrect != nil && *settings.AutoCorrect) {
			p.opMu.Unlock()
			continue // booking control takes precedence
		}
		err = p.set(ctx, d, a.On, "schedule")
		p.opMu.Unlock()
		if err != nil {
			// Tried again on the next round; the device's health records it.
			p.s.log.Warn("scheduled switch failed", "device", d.Name, "to", state, "err", err)
			continue
		}
		p.s.Hotel.MarkScheduleFired(ctx, a.ScheduleID, a.At)
	}
}
