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
// while after check-out, on for a while for cleaning, and opens incidents
// for power left on in empty rooms and for devices that stop answering
// (T31; the incidents are stored, see hotel/power_incidents.go).
type power struct {
	discovery discovery
	s         *Server
	offDelay  time.Duration
	cleaning  time.Duration // how long a cleaning allowance lasts

	mu       sync.Mutex
	pending  map[int64]*time.Timer // room -> scheduled switch-off
	cleaners map[int64]*time.Timer // allowance -> its end
	// goingOff counts, per room, switch-offs of ours still to finish: the
	// power is meant to be on until then, so it is not tamper (T103).
	goingOff map[int64]int
	// beforeCheck, in tests, runs just before a sweep checks a device.
	beforeCheck func()
}

func newPower(s *Server, offDelay, cleaning time.Duration) *power {
	return &power{s: s, offDelay: offDelay, cleaning: cleaning, pending: map[int64]*time.Timer{}, cleaners: map[int64]*time.Timer{}, goingOff: map[int64]int{}}
}

func device(d hotel.PowerDevice, port int) *tuya.Device {
	return &tuya.Device{ID: d.DeviceID, Key: d.LocalKey, IP: d.IP, Version: d.Version, Port: port, Timeout: 4 * time.Second}
}

// cancelOff stops a room's waiting switch-off. The caller holds p.mu.
func (p *power) cancelOff(roomID int64) {
	if t := p.pending[roomID]; t != nil {
		if t.Stop() { // it will not run, so it won't count itself done
			p.offDone(roomID)
		}
		delete(p.pending, roomID)
	}
}

// offDone counts one switch-off finished. The caller holds p.mu.
func (p *power) offDone(roomID int64) {
	if p.goingOff[roomID]--; p.goingOff[roomID] <= 0 {
		delete(p.goingOff, roomID)
	}
}

func (p *power) isGoingOff(roomID int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.goingOff[roomID] > 0
}

// roomEvent is called by the hotel core after check-in / check-out.
func (p *power) roomEvent(roomID int64, event string) {
	p.mu.Lock()
	p.cancelOff(roomID)
	if event == "check_out" {
		p.goingOff[roomID]++
		p.pending[roomID] = time.AfterFunc(p.offDelay, func() {
			p.mu.Lock()
			delete(p.pending, roomID)
			p.mu.Unlock()
			defer func() {
				p.mu.Lock()
				p.offDone(roomID)
				p.mu.Unlock()
			}()
			// Only the device types chosen to switch off at check-out (T32).
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if list, err := p.s.Hotel.CheckoutPowerForRoom(ctx, roomID); err == nil {
				p.switchDevices(ctx, list, false, "guest checked out")
			}
		})
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	if event == "check_in" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		p.s.Hotel.ResolveRoomTamper(ctx, roomID, "guest checked in")
		cancel()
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
	p.switchDevices(ctx, list, on, why)
}

// waitPowerRetry waits only while this switching operation is still live.
func waitPowerRetry(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

// retryPowerSwitch preserves three attempts and the original backoff between
// attempts, without sleeping after a final failure or starting after expiry.
func retryPowerSwitch(ctx context.Context, attempt func() error, wait func(context.Context, time.Duration) error) error {
	for n := 1; n <= 3; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := attempt()
		if err == nil || n == 3 {
			return err
		}
		if err := wait(ctx, time.Duration(n)*2*time.Second); err != nil {
			return err
		}
	}
	return nil
}

// switchDevices switches devices one at a time, retrying each a few times.
// Once the shared deadline expires, do not walk the rest of the device list.
func (p *power) switchDevices(ctx context.Context, list []hotel.PowerDevice, on bool, why string) {
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		err := retryPowerSwitch(ctx, func() error {
			return p.set(ctx, d, on, why)
		}, waitPowerRetry)
		if err != nil {
			p.s.log.Warn("could not switch room power", "room", d.RoomNumber, "device", d.Name, "err", err)
		}
	}
}

func (p *power) set(ctx context.Context, d hotel.PowerDevice, on bool, why string) error {
	dps, err := device(d, p.s.cfg.TuyaPort).Set(ctx, map[string]any{d.SwitchDP: on})
	state := "off"
	if on {
		state = "on"
	}
	if err != nil {
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return err
	}
	if err := p.s.Hotel.RecordEnergy(ctx, d, dps); err != nil {
		p.s.log.Warn("could not save energy", "device", d.ID, "err", err)
	}
	p.s.Hotel.RecordPower(ctx, d.ID, state, "")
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
	dps, err := device(d, p.s.cfg.TuyaPort).Status(ctx)
	if err != nil {
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return "", err
	}
	on, ok := tuya.IsOn(dps, d.SwitchDP)
	if !ok {
		err := fmt.Errorf("data point %s is not a switch on this device", d.SwitchDP)
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return "", err
	}
	state := map[bool]string{true: "on", false: "off"}[on]
	if err := p.s.Hotel.RecordEnergy(ctx, d, dps); err != nil {
		p.s.log.Warn("could not save energy", "device", d.ID, "err", err)
	}
	p.s.Hotel.RecordPower(ctx, d.ID, state, "")
	return state, nil
}

// sweep checks every device, one at a time (rule 13 at the hotel: never all
// at once). Each check updates the device's health, so one that fails
// hotel.UnreachableAfter checks in a row opens an unreachable incident. A
// device on in a room nobody is checked into, with no cleaning allowance
// running, opens a tamper incident; it resolves when the power is seen off.
func (p *power) sweep(ctx context.Context) {
	p.endExpiredCleaning(ctx)
	list, err := p.s.Hotel.PowerDevicesWithKeys(ctx)
	if err != nil {
		return
	}
	vacant := map[int64]bool{}
	if vl, err := p.s.Hotel.VacantRoomPower(ctx); err == nil {
		for _, d := range vl {
			vacant[d.ID] = true
		}
	}
	cleaning, _ := p.s.Hotel.CleaningRooms(ctx)
	scheduled, _ := p.s.Hotel.ScheduledOn(ctx) // on because of a schedule: not tamper (T32)
	// Only types the hotel switches off at check-out count as tamper: a
	// socket left on for a fridge on purpose is not (T32).
	offTypes := map[string]bool{}
	if ps, err := p.s.Hotel.PowerSettings(ctx); err == nil {
		for _, k := range ps.CheckoutOff {
			offTypes[k] = true
		}
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		// Looked at before and after the check, which takes a moment: a room
		// whose power we are about to switch off, or just have (T103).
		off := d.RoomID != nil && p.isGoingOff(*d.RoomID)
		if p.beforeCheck != nil {
			p.beforeCheck()
		}
		state, err := p.Check(ctx, d.ID)
		if off || (d.RoomID != nil && p.isGoingOff(*d.RoomID)) {
			continue
		}
		if err != nil || state != "on" || !vacant[d.ID] || (d.RoomID != nil && cleaning[*d.RoomID]) || scheduled[d.ID] || !offTypes[d.Kind] {
			continue
		}
		if d.RoomID != nil { // someone may have checked in, or started cleaning, since the lists were read
			if now, err := p.s.Hotel.CleaningRooms(ctx); err != nil || now[*d.RoomID] {
				continue
			}
			if busy, err := p.s.Hotel.RoomOccupied(ctx, *d.RoomID); err != nil || busy {
				continue
			}
		}
		why := d.Name + " is on but nobody is checked in"
		opened, err := p.s.Hotel.OpenTamper(ctx, d.ID, why)
		if err == nil && opened { // once per incident; the alert goes through the VPS (rule 1)
			p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_on_vacant_room", "room "+d.RoomNumber, why)
		}
	}
}

// Clean switches an empty room's power on for the cleaning allowance; it
// goes off again by itself.
func (p *power) Clean(ctx context.Context, roomID int64, by hotel.Actor) (hotel.PowerAllowance, error) {
	a, err := p.s.Hotel.StartCleaning(ctx, roomID, by, p.cleaning)
	if err != nil {
		return a, err
	}
	p.mu.Lock()
	p.cancelOff(roomID) // a check-out switch-off still waiting
	p.mu.Unlock()
	// Switch in the background: a device that does not answer is retried for
	// several seconds, and housekeeping should not wait for that.
	go p.switchRoom(roomID, true, "cleaning, by "+by.Name)
	p.scheduleCleaningEnd(a, p.cleaning)
	return a, nil
}

func (p *power) scheduleCleaningEnd(a hotel.PowerAllowance, after time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.cleaners[a.ID]; ok {
		return
	}
	p.cleaners[a.ID] = time.AfterFunc(max(after, 0), func() {
		p.mu.Lock()
		delete(p.cleaners, a.ID)
		p.mu.Unlock()
		p.endCleaning(a)
	})
}

// endCleaning switches the room off, unless a guest has checked in.
func (p *power) endCleaning(a hotel.PowerAllowance) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Ending the allowance comes before the power goes off, so a sweep in
	// between would see an empty room with its power on.
	p.mu.Lock()
	p.goingOff[a.RoomID]++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.offDone(a.RoomID)
		p.mu.Unlock()
	}()
	ended, err := p.s.Hotel.EndAllowance(ctx, a.ID)
	if err != nil || !ended {
		return
	}
	if busy, _ := p.s.Hotel.RoomOccupied(ctx, a.RoomID); !busy {
		p.switchRoom(a.RoomID, false, "cleaning time over")
	}
}

// endExpiredCleaning ends allowances whose time is up, and gives running
// ones a timer, for example after the hotel PC restarted.
func (p *power) endExpiredCleaning(ctx context.Context) {
	list, err := p.s.Hotel.RunningAllowances(ctx)
	if err != nil {
		return
	}
	for _, a := range list {
		ends, err := time.Parse(time.RFC3339, a.EndsAt)
		if err != nil {
			continue
		}
		p.scheduleCleaningEnd(a, time.Until(ends))
	}
}

func (p *power) sweepLoop(ctx context.Context, every time.Duration) {
	p.endExpiredCleaning(ctx) // pick up allowances that were running before a restart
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
