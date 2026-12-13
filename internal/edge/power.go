package edge

import (
	"context"
	"fmt"
	"sync"
	"time"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

// power switches room breakers: on when a guest checks in, off a short
// while after check-out, and flags power left on in empty rooms.
type power struct {
	s        *Server
	offDelay time.Duration

	mu      sync.Mutex
	pending map[int64]*time.Timer // room -> scheduled switch-off
	flagged map[int64]bool        // device -> already reported on in an empty room
}

func newPower(s *Server, offDelay time.Duration) *power {
	return &power{s: s, offDelay: offDelay, pending: map[int64]*time.Timer{}, flagged: map[int64]bool{}}
}

func device(d hotel.PowerDevice, port int) *tuya.Device {
	return &tuya.Device{ID: d.DeviceID, Key: d.LocalKey, IP: d.IP, Version: d.Version, Port: port, Timeout: 4 * time.Second}
}

// roomEvent is called by the hotel core after check-in / check-out.
func (p *power) roomEvent(roomID int64, event string) {
	p.mu.Lock()
	if t := p.pending[roomID]; t != nil {
		t.Stop()
		delete(p.pending, roomID)
	}
	if event == "check_out" {
		p.pending[roomID] = time.AfterFunc(p.offDelay, func() {
			p.mu.Lock()
			delete(p.pending, roomID)
			p.mu.Unlock()
			p.switchRoom(roomID, false, "guest checked out")
		})
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	if event == "check_in" {
		p.switchRoom(roomID, true, "guest checked in")
	}
}

func (p *power) switchRoom(roomID int64, on bool, why string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	list, err := p.s.Hotel.AutoPowerForRoom(ctx, roomID)
	if err != nil {
		return
	}
	for _, d := range list {
		var err error
		for attempt := 1; attempt <= 3; attempt++ { // devices drop the odd connection
			if err = p.set(ctx, d, on, why); err == nil {
				break
			}
			time.Sleep(time.Duration(attempt) * 2 * time.Second)
		}
		if err != nil {
			p.s.log.Warn("could not switch room power", "room", d.RoomNumber, "device", d.Name, "err", err)
		}
	}
}

func (p *power) set(ctx context.Context, d hotel.PowerDevice, on bool, why string) error {
	_, err := device(d, p.s.cfg.TuyaPort).Set(ctx, map[string]any{d.SwitchDP: on})
	state := "off"
	if on {
		state = "on"
	}
	if err != nil {
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return err
	}
	p.s.Hotel.RecordPower(ctx, d.ID, state, "")
	p.mu.Lock()
	delete(p.flagged, d.ID)
	p.mu.Unlock()
	p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_"+state, "room "+d.RoomNumber, d.Name+": "+why)
	return nil
}

// Switch turns a device on or off by hand.
func (p *power) Switch(ctx context.Context, id int64, on bool, by string) error {
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil {
		return err
	}
	return p.set(ctx, d, on, "switched by "+by)
}

// Check reads a device's state.
func (p *power) Check(ctx context.Context, id int64) (string, error) {
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil {
		return "", err
	}
	st, err := device(d, p.s.cfg.TuyaPort).Status(ctx)
	if err != nil {
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return "", err
	}
	on, ok := tuya.IsOn(st, d.SwitchDP)
	if !ok {
		err := fmt.Errorf("data point %s is not a switch on this device", d.SwitchDP)
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return "", err
	}
	state := map[bool]string{true: "on", false: "off"}[on]
	p.s.Hotel.RecordPower(ctx, d.ID, state, "")
	return state, nil
}

// sweep reports power left on in rooms nobody is checked into (a common
// sign of a room being used without a booking).
func (p *power) sweep(ctx context.Context) {
	list, err := p.s.Hotel.VacantRoomPower(ctx)
	if err != nil {
		return
	}
	for _, d := range list {
		state, err := p.Check(ctx, d.ID)
		if err != nil || state != "on" {
			continue
		}
		p.mu.Lock()
		already := p.flagged[d.ID]
		p.flagged[d.ID] = true
		p.mu.Unlock()
		if !already {
			p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_on_vacant_room", "room "+d.RoomNumber,
				d.Name+" is on but nobody is checked in")
			// The owner's alert goes through the VPS (rule 1, T29).
			p.s.Hotel.RecordEvent(ctx, hotel.EventPowerTamper, "Room "+d.RoomNumber, d.Name+" is on but nobody is checked in")
		}
	}
}

func (p *power) sweepLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.sweep(ctx)
		}
	}
}
