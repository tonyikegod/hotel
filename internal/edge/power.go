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

	turns    turns      // one conversation at a time with each switch
	eventMu  sync.Mutex // one check-in or check-out at a time; no network under it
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
	// Room hooks are asynchronous: ignore events superseded by another stay.
	p.eventMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	busy, err := p.s.Hotel.RoomOccupied(ctx, roomID)
	if err != nil || (event == "check_in") != busy {
		cancel()
		p.eventMu.Unlock()
		return
	}
	if err := p.s.Hotel.RemoveRoomOverrides(ctx, roomID); err != nil {
		p.s.log.Warn("could not clear power override", "err", err)
	}
	after := p.offAfter(ctx)
	cancel()
	p.mu.Lock()
	p.eventMu.Unlock()
	p.cancelOff(roomID)
	if event == "check_out" {
		p.goingOff[roomID]++
		p.pending[roomID] = time.AfterFunc(after, func() {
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

// switchDevices switches a room's devices, each on its own, retrying a few
// times: an AC that doesn't answer doesn't keep the lights waiting.
func (p *power) switchDevices(ctx context.Context, list []hotel.PowerDevice, on bool, why string) {
	each(ctx, list, switchAtOnce, func(_ int, d hotel.PowerDevice) {
		err := retryPowerSwitch(ctx, func() error {
			defer p.turns.take(d.ID)()
			// A delayed checkout must never turn off the next guest.
			if d.RoomID != nil {
				fresh, err := p.s.Hotel.PowerDeviceWithKey(ctx, d.ID)
				if err != nil {
					return err
				}
				if fresh.RoomID == nil || *fresh.RoomID != *d.RoomID {
					return nil
				}
				d = fresh
				if d.RoomID == nil || !d.Auto || d.MustStayOn || p.s.Hotel.ActivePowerOverride(d) {
					return nil
				}
				busy, err := p.s.Hotel.RoomOccupied(ctx, *d.RoomID)
				if err != nil {
					return err
				}
				clean, err := p.s.Hotel.CleaningRooms(ctx)
				if err != nil {
					return err
				}
				if on != (busy || clean[*d.RoomID]) {
					return nil
				}
			}
			return p.set(ctx, d, on, why)
		}, waitPowerRetry)
		if err != nil {
			p.s.log.Warn("could not switch room power", "room", d.RoomNumber, "device", d.Name, "err", err)
		}
	})
}

// offAfter is how long after a guest leaves the power goes off.
func (p *power) offAfter(ctx context.Context) time.Duration {
	if s, err := p.s.Hotel.PowerSettings(ctx); err == nil && *s.OffAfterMin > 0 {
		return time.Duration(*s.OffAfterMin) * time.Minute
	}
	return p.offDelay
}

// cleaningFor is how long cleaning power lasts.
func (p *power) cleaningFor(ctx context.Context) time.Duration {
	if s, err := p.s.Hotel.PowerSettings(ctx); err == nil && *s.CleaningMin > 0 {
		return time.Duration(*s.CleaningMin) * time.Minute
	}
	return p.cleaning
}

// set switches a device and waits for it to confirm. The caller has its turn.
func (p *power) set(ctx context.Context, d hotel.PowerDevice, on bool, why string) error {
	if d.MustStayOn && !on {
		return hotel.ErrMustStayOn
	}
	dev := device(d, p.s.cfg.TuyaPort)
	dps, err := dev.Set(ctx, map[string]any{d.SwitchDP: on})
	if err == nil {
		actual, ok := tuya.IsOn(dps, d.SwitchDP)
		if !ok { // acknowledgement alone is not a confirmed relay state
			dps, err = dev.Status(ctx)
			actual, ok = tuya.IsOn(dps, d.SwitchDP)
		}
		if err == nil && (!ok || actual != on) {
			err = fmt.Errorf("device did not confirm requested power state")
		}
	}
	state := "off"
	if on {
		state = "on"
	}
	p.turns.heard(d, err == nil)
	if err != nil {
		p.s.Hotel.RecordPower(ctx, d.ID, "", err.Error())
		return err
	}
	if err := p.s.Hotel.RecordEnergy(ctx, d, dps); err != nil {
		p.s.log.Warn("could not save energy", "device", d.ID, "err", err)
	}
	if err := p.s.Hotel.RecordPower(ctx, d.ID, state, ""); err != nil {
		return err
	}
	return p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_"+state, "room "+d.RoomNumber, d.Name+": "+why)
}

// Switch turns a device on or off by hand.
//
// A request can wait its turn while others are switched. What the person may
// do is looked up again just before, so a permission taken away meanwhile
// counts.
func (p *power) Switch(ctx context.Context, id int64, on bool, by hotel.Actor, reason string, length time.Duration) error {
	defer p.turns.take(id)()
	if err := p.mayOverride(ctx, by); err != nil {
		return err
	}
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil {
		return err
	}
	if err := p.s.Hotel.RecordPowerOverride(ctx, id, on, by, reason, length); err != nil {
		return err
	}
	return p.set(ctx, d, on, "switched by "+by.Name+": "+reason)
}

func (p *power) mayOverride(ctx context.Context, by hotel.Actor) error {
	if by.ID == 0 { // the program itself
		return nil
	}
	st, err := p.s.Hotel.GetStaff(ctx, by.ID)
	if err != nil {
		return err
	}
	if !st.Active || !st.Can(hotel.PermPowerOverride) {
		return &hotel.Error{Code: "not_allowed", Msg: "you may not switch power by hand any more"}
	}
	return nil
}

// Automatic gives a device back to booking control before its time, and
// switches it to what it should be now.
func (p *power) Automatic(ctx context.Context, id int64, by hotel.Actor) error {
	defer p.turns.take(id)()
	if err := p.mayOverride(ctx, by); err != nil {
		return err
	}
	ended, err := p.s.Hotel.EndPowerOverride(ctx, id, by)
	if err != nil || !ended {
		return err
	}
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil || d.RoomID == nil || !d.Auto {
		return err
	}
	rooms, err := p.s.Hotel.PowerRooms(ctx)
	if err != nil {
		return err
	}
	for _, r := range rooms {
		for _, s := range r.Devices {
			if s.ID == id && s.Want != "" && s.Want != s.State {
				return p.set(ctx, d, s.Want == "on", "back to automatic, by "+by.Name)
			}
		}
	}
	return nil
}

// Check reads a device's state.
func (p *power) Check(ctx context.Context, id int64) (string, error) {
	defer p.turns.take(id)()
	return p.check(ctx, id)
}

// check is Check for a caller that has the device's turn.
func (p *power) check(ctx context.Context, id int64) (string, error) {
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil {
		return "", err
	}
	dps, err := device(d, p.s.cfg.TuyaPort).Status(ctx)
	p.turns.heard(d, err == nil)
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

// sweep checks every device, a few at a time (rule 13 at the hotel: never all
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
	settings, err := p.s.Hotel.PowerSettings(ctx)
	if err != nil {
		return
	}
	offTypes := map[string]bool{}
	for _, k := range settings.CheckoutOff {
		offTypes[k] = true
	}
	each(ctx, list, sweepAtOnce, func(_ int, d hotel.PowerDevice) {
		if p.turns.resting(d.ID) {
			return
		}
		// Preserve the before/after checkout grace and refresh live policy
		// after the device probe, which can take several seconds.
		off := d.RoomID != nil && p.isGoingOff(*d.RoomID)
		if p.beforeCheck != nil {
			p.beforeCheck()
		}
		defer p.turns.take(d.ID)()
		p.reconcileDevice(ctx, d.ID, off, offTypes, settings.AutoCorrect != nil && *settings.AutoCorrect)
	})
}

func (p *power) reconcileDevice(ctx context.Context, id int64, goingOff bool, offTypes map[string]bool, correct bool) {
	state, err := p.check(ctx, id)
	if err != nil {
		return
	}
	p.reconcileObserved(ctx, id, state, goingOff, offTypes, correct)
}

// reconcileObserved also runs during the fast health probe, without a
// second device session or energy sample.
func (p *power) reconcileObserved(ctx context.Context, id int64, state string, goingOff bool, offTypes map[string]bool, correct bool) {
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil || d.RoomID == nil || !d.Auto || d.MustStayOn {
		return
	}
	if goingOff || p.isGoingOff(*d.RoomID) {
		return
	}
	busy, err := p.s.Hotel.RoomOccupied(ctx, *d.RoomID)
	if err != nil {
		return
	}
	clean, err := p.s.Hotel.CleaningRooms(ctx)
	if err != nil {
		return
	}
	if p.s.Hotel.ActivePowerOverride(d) {
		// An authorized temporary deviation is not tamper. Retry the
		// requested state on the next sweep if the device missed it.
		if (state == "on") != d.OverrideOn {
			_ = p.set(ctx, d, d.OverrideOn, "manual override")
		}
		return
	}
	// On expiry return to booking control even if continuous correction
	// was turned off. An authorized override is not a tamper incident.
	if d.OverrideUntil != "" {
		want := busy || clean[*d.RoomID]
		if want || offTypes[d.Kind] {
			if (state == "on") != want {
				if err := p.set(ctx, d, want, "manual override expired"); err != nil {
					return
				}
			}
		}
		_ = p.s.Hotel.ClearExpiredPowerOverride(ctx, d)
		return
	}
	if busy || clean[*d.RoomID] {
		if correct && state != "on" {
			_ = p.set(ctx, d, true, "restore occupied/cleaning room power")
		}
		return
	}
	if state != "on" || !offTypes[d.Kind] {
		return
	}
	// When automatic correction is disabled preserve legacy schedule and
	// incident monitoring. In enforcement mode room occupancy wins.
	if !correct {
		scheduled, err := p.s.Hotel.ScheduledOn(ctx)
		if err != nil || scheduled[d.ID] {
			return
		}
	}
	why := d.Name + " is on but nobody is checked in"
	opened, err := p.s.Hotel.OpenTamper(ctx, d.ID, why)
	if err != nil {
		return
	}
	if opened {
		p.s.Hotel.Audit(ctx, hotel.Actor{Name: "system"}, "power_on_vacant_room", "room "+d.RoomNumber, why)
	}
	if correct {
		_ = p.set(ctx, d, false, "restore vacant room power")
	}

}

// Clean switches an empty room's power on for the cleaning allowance; it
// goes off again by itself.
func (p *power) Clean(ctx context.Context, roomID int64, by hotel.Actor) (hotel.PowerAllowance, error) {
	length := p.cleaningFor(ctx)
	a, err := p.s.Hotel.StartCleaning(ctx, roomID, by, length)
	if err != nil {
		return a, err
	}
	p.mu.Lock()
	p.cancelOff(roomID) // a check-out switch-off still waiting
	p.mu.Unlock()
	// Switch in the background: a device that does not answer is retried for
	// several seconds, and housekeeping should not wait for that.
	go p.switchRoom(roomID, true, "cleaning, by "+by.Name)
	p.scheduleCleaningEnd(a, length)
	return a, nil
}

// MoreCleaning makes running cleaning power last its full length from now.
func (p *power) MoreCleaning(ctx context.Context, roomID int64, by hotel.Actor) (hotel.PowerAllowance, error) {
	length := p.cleaningFor(ctx)
	a, err := p.s.Hotel.MoreCleaning(ctx, roomID, by, length)
	if err != nil {
		return a, err
	}
	p.mu.Lock()
	if t := p.cleaners[a.ID]; t != nil {
		t.Stop()
		delete(p.cleaners, a.ID)
	}
	p.mu.Unlock()
	p.scheduleCleaningEnd(a, length)
	return a, nil
}

// CleaningDone ends cleaning power before its time.
func (p *power) CleaningDone(ctx context.Context, roomID int64, by hotel.Actor) error {
	a, err := p.s.Hotel.RunningCleaning(ctx, roomID)
	if err != nil {
		return err
	}
	p.mu.Lock()
	if t := p.cleaners[a.ID]; t != nil {
		t.Stop()
		delete(p.cleaners, a.ID)
	}
	p.mu.Unlock()
	if err := p.s.Hotel.Audit(ctx, by, "power_cleaning_done", "room "+a.RoomNumber, ""); err != nil {
		return err
	}
	go p.endCleaning(a)
	return nil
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
		// Made longer at the very last moment: wait for the new end.
		if now, err := p.s.Hotel.RunningCleaning(context.Background(), a.RoomID); err == nil && now.ID == a.ID && now.EndsAt > a.EndsAt {
			return
		}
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
	p.sweep(ctx) // restore booking policy and allowances after a restart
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
