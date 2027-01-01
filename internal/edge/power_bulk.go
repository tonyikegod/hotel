package edge

import (
	"context"
	"time"

	"hms/internal/hotel"
)

// Room all-off, switching several devices together, and daily schedules
// (T32).

// bulkTime is the longest one request for several devices may take.
const bulkTime = 50 * time.Second

// RoomOff switches off every device in a room, automatic or not, except what
// must stay on.
func (p *power) RoomOff(ctx context.Context, roomID int64, by hotel.Actor, reason string, length time.Duration) ([]hotel.PowerResult, error) {
	list, err := p.s.Hotel.RoomPowerDevices(ctx, roomID)
	if err != nil {
		return nil, err
	}
	return p.switchEach(ctx, list, false, by, reason, length), nil
}

// Bulk switches the chosen devices on or off together.
func (p *power) Bulk(ctx context.Context, ids []int64, on bool, by hotel.Actor, reason string, length time.Duration) ([]hotel.PowerResult, error) {
	if len(ids) == 0 || len(ids) > 200 {
		return nil, &hotel.Error{Code: "invalid", Msg: "choose between 1 and 200 devices"}
	}
	var list []hotel.PowerDevice
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
		if err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return p.switchEach(ctx, list, on, by, reason, length), nil
}

// switchEach says for every device how it went: nothing is called done that
// the device itself didn't confirm.
func (p *power) switchEach(ctx context.Context, list []hotel.PowerDevice, on bool, by hotel.Actor, reason string, length time.Duration) []hotel.PowerResult {
	ctx, cancel := context.WithTimeout(ctx, bulkTime)
	defer cancel()
	out := make([]hotel.PowerResult, len(list))
	for i, d := range list {
		out[i] = hotel.PowerResult{DeviceID: d.ID, Name: d.Name, Error: "not reached in time, so it was not asked"}
	}
	each(ctx, list, switchAtOnce, func(i int, d hotel.PowerDevice) {
		if d.MustStayOn && !on {
			out[i].Kept, out[i].Error = true, "must always stay on"
			return
		}
		if err := p.Switch(ctx, d.ID, on, by, reason, length); err != nil {
			out[i].Error = err.Error()
			return
		}
		out[i].OK, out[i].Error = true, ""
	})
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
		done := p.turns.take(a.DeviceID)
		d, err = p.s.Hotel.PowerDeviceWithKey(ctx, a.DeviceID)
		if err != nil {
			done()
			continue
		}
		settings, settingsErr := p.s.Hotel.PowerSettings(ctx)
		if settingsErr != nil {
			done()
			continue
		}
		if d.MustStayOn || p.s.Hotel.ActivePowerOverride(d) || (d.Auto && d.RoomID != nil && settings.AutoCorrect != nil && *settings.AutoCorrect) {
			done()
			continue // booking control takes precedence
		}
		err = p.set(ctx, d, a.On, "schedule")
		done()
		if err != nil {
			// Tried again on the next round; the device's health records it.
			p.s.log.Warn("scheduled switch failed", "device", d.Name, "to", state, "err", err)
			continue
		}
		p.s.Hotel.MarkScheduleFired(ctx, a.ScheduleID, a.At)
	}
}
