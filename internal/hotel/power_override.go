package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const ManualPowerDuration = 30 * time.Minute

// RecordPowerOverride records the authenticated operator and reason before
// any LAN command. An automatic room device gets a bounded override; common
// area/manual devices keep their existing manual behavior. The owner learns
// of the request even if the switch fails; actual state is recorded separately.
func (h *Hotel) RecordPowerOverride(ctx context.Context, id int64, on bool, by Actor, reason string) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 300 {
		return invalid("give a reason for manual power (1–300 characters)")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var name, room string
		var automatic bool
		if err := tx.QueryRow(`SELECT p.name, COALESCE(r.number,''), p.auto AND p.room_id IS NOT NULL
			FROM power_devices p LEFT JOIN rooms r ON r.id=p.room_id WHERE p.id=?`, id).Scan(&name, &room, &automatic); err != nil {
			return err
		}
		until := ""
		if automatic {
			until = ts(now.Add(ManualPowerDuration))
		}
		if _, err := tx.Exec(`UPDATE power_devices SET override_until=?, override_on=?, updated_at=? WHERE id=?`, until, on, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "power_devices", id); err != nil {
			return err
		}
		state := "off"
		if on {
			state = "on"
		}
		subject := name
		if room != "" {
			subject = "Room " + room + " / " + name
		}
		details := fmt.Sprintf("%s requested %s: %s", by.Name, state, reason)
		if until != "" {
			details += " (30-minute override)"
		}
		if err := h.auditTx(tx, now, by, "power_override", subject, details); err != nil {
			return err
		}
		return h.event(tx, now, EventPowerOverride, subject, details)
	})
}

// RemoveRoomOverrides returns automatic devices to booking control when a
// guest arrives or leaves. All affected rows are replicated atomically.
func (h *Hotel) RemoveRoomOverrides(ctx context.Context, roomID int64) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM power_devices WHERE room_id=? AND override_until!=''`, roomID)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		now := h.now()
		for _, id := range ids {
			if _, err := tx.Exec(`UPDATE power_devices SET override_until='', updated_at=? WHERE id=?`, ts(now), id); err != nil {
				return err
			}
			if err := logChange(tx, now, "power_devices", id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ActivePowerOverride uses the hotel clock (also after a PC restart).
func (h *Hotel) ActivePowerOverride(d PowerDevice) bool {
	until, err := time.Parse(time.RFC3339, d.OverrideUntil)
	return err == nil && h.now().Before(until)
}

// ClearExpiredPowerOverride consumes only the specific expired override
// observed by the scheduler, never a newly issued command.
func (h *Hotel) ClearExpiredPowerOverride(ctx context.Context, d PowerDevice) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`UPDATE power_devices SET override_until='', updated_at=? WHERE id=? AND override_until=? AND override_until!='' AND override_until<=?`, ts(now), d.ID, d.OverrideUntil, ts(now))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return logChange(tx, now, "power_devices", d.ID)
	})
}
