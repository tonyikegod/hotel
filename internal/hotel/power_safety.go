package hotel

import (
	"database/sql"
	"strings"
	"time"
)

// What keeps room power safe to leave alone (#272): equipment that must stay
// on, and one alert instead of fifty when the whole site goes silent.

// mustStayOnByName recognises, when a device is added, equipment nobody
// should switch off by accident. An admin can change the mark.
func mustStayOnByName(name string) bool {
	n := strings.ToLower(name)
	for _, w := range []string{"fire alarm", "smoke", "emergency", "medical", "oxygen", "fridge", "freezer"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

func pauseSchedules(tx *sql.Tx, now time.Time, deviceID int64) error {
	rows, err := tx.Query(`SELECT id FROM power_schedules WHERE device_id = ? AND enabled = 1`, deviceID)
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
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE power_schedules SET enabled = 0, updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
			return err
		}
		if err := logChange(tx, now, "power_schedules", id); err != nil {
			return err
		}
	}
	return nil
}

// manySilent is how many devices must be silent before it is called one
// trouble of the whole site (the Wi-Fi, the router or the electricity), not
// so many broken devices.
func manySilent(all int) int {
	if all <= 10 {
		return 3
	}
	return 5
}

// siteSilence looks, after a device stopped or started answering, whether
// many are silent together. It tells the owner once when that begins and the
// desk once when it is over, and says whether it is going on, so that single
// devices are then not told one by one. We can't see which of the three
// possible causes it is, and say so.
//
// Half an hour later a device that stops answering is told by itself again:
// a few switches that stay broken must not hide the next one.
func (h *Hotel) siteSilence(tx *sql.Tx, now time.Time) (bool, error) {
	var since string
	var all, silent int
	if err := tx.QueryRow(`SELECT many_since FROM power_settings WHERE id = 1`).Scan(&since); err != nil {
		return false, err
	}
	if err := tx.QueryRow(`SELECT COUNT(*), COUNT(CASE WHEN health = 'unreachable' THEN 1 END) FROM power_devices`).Scan(&all, &silent); err != nil {
		return false, err
	}
	set := func(at string) error {
		if _, err := tx.Exec(`UPDATE power_settings SET many_since = ?, updated_at = ? WHERE id = 1`, at, ts(now)); err != nil {
			return err
		}
		return logChange(tx, now, "power_settings", 1)
	}
	switch {
	case since == "" && silent >= manySilent(all):
		if err := set(ts(now)); err != nil {
			return true, err
		}
		return true, h.event(tx, now, EventDeviceUnreachable, itoa(int64(silent))+" of "+itoa(int64(all))+" power switches",
			"Many stopped answering together. The cause may be the Wi-Fi, the router or the electricity; the hotel computer can't tell which. Switches that don't answer stay as they are.")
	case since != "" && silent < manySilent(all):
		if err := set(""); err != nil {
			return false, err
		}
		return true, h.notify(tx, now, NotePower, "Most power switches answer again",
			"Contact is back. This doesn't prove that the electricity failed or came back.", "#/power", "")
	}
	began, err := time.Parse(time.RFC3339, since)
	return err == nil && now.Sub(began) < 30*time.Minute, nil
}
