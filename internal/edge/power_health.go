package edge

import (
	"context"
	"fmt"
	"time"

	"hms/internal/hotel"
	"hms/internal/tuya"
)

// healthSweep checks reachability without routine energy sampling. Automatic
// room devices also reconcile booking policy, only switching mismatched loads.
// Like the normal power sweep, each device has one conversation at a time and
// only a few are asked at once, to protect the hotel's LAN.
func (p *power) healthSweep(ctx context.Context) {
	list, err := p.s.Hotel.PowerDevicesWithKeys(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.s.log.Warn("could not list power devices", "err", err)
		}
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
		off := d.RoomID != nil && p.isGoingOff(*d.RoomID)
		defer p.turns.take(d.ID)()
		p.healthDevice(ctx, d.ID, off, offTypes, settings.AutoCorrect != nil && *settings.AutoCorrect)
	})
}

func (p *power) healthDevice(ctx context.Context, id int64, off bool, offTypes map[string]bool, correct bool) {
	d, err := p.s.Hotel.PowerDeviceWithKey(ctx, id)
	if err != nil {
		return
	}
	probe := device(d, p.s.cfg.TuyaPort)
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	dps, err := probe.Status(probeCtx)
	cancel()
	if ctx.Err() == nil {
		p.turns.heard(d, err == nil)
	}
	state, message := "", ""
	if err != nil {
		message = err.Error()
	} else if on, ok := tuya.IsOn(dps, d.SwitchDP); !ok {
		message = fmt.Sprintf("data point %s is not a switch on this device", d.SwitchDP)
	} else if on {
		state = "on"
	} else {
		state = "off"
	}
	if ctx.Err() != nil {
		return
	}
	if err := p.s.Hotel.ObservePower(ctx, d, state, message); err != nil {
		if ctx.Err() == nil {
			p.s.log.Warn("could not save power observation", "device", d.ID, "err", err)
		}
		return
	}
	if message == "" && d.Auto && d.RoomID != nil {
		p.reconcileObserved(ctx, id, state, off, offTypes, correct)
	}

}

// monitorLoop serializes both sweeps; there is never a second background
// device session competing with the first. Explicit legacy intervals still
// work, including tests that request no extra health sweeps.
func (p *power) monitorLoop(ctx context.Context, fullEvery, healthEvery time.Duration) {
	if healthEvery <= 0 || healthEvery >= fullEvery {
		p.sweepLoop(ctx, fullEvery)
		return
	}
	p.sweep(ctx) // restore state immediately on startup, not at the first full sample
	full := time.NewTicker(fullEvery)
	defer full.Stop()
	fast := time.NewTicker(healthEvery)
	defer fast.Stop()
	for ctx.Err() == nil {
		// Give energy and tamper checks priority if a slow health round
		// overlapped their scheduled time.
		select {
		case <-full.C:
			p.sweep(ctx)
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return
		case <-full.C:
			p.sweep(ctx)
		case <-fast.C:
			p.healthSweep(ctx)
		}
	}
}
