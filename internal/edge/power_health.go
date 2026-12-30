package edge

import (
	"context"
	"fmt"
	"time"

	"hms/internal/tuya"
)

// healthSweep checks reachability without sampling energy or switching loads.
// Like the normal power sweep, probes run one at a time to protect devices
// with limited local sessions and the hotel's LAN.
func (p *power) healthSweep(ctx context.Context) {
	list, err := p.s.Hotel.PowerDevicesWithKeys(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.s.log.Warn("could not list power devices", "err", err)
		}
		return
	}
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		probe := device(d, p.s.cfg.TuyaPort)
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		dps, err := probe.Status(probeCtx)
		cancel()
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
			return // shutdown is not a failed device check
		}
		if err := p.s.Hotel.ObservePower(ctx, d, state, message); err != nil && ctx.Err() == nil {
			p.s.log.Warn("could not save power observation", "device", d.ID, "err", err)
		}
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
	p.endExpiredCleaning(ctx)
	p.healthSweep(ctx)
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
