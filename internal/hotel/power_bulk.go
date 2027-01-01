package hotel

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Device types, what switches off at check-out, and daily schedules (T32).

// PowerKinds are the device types, in the order staff see them.
var PowerKinds = []string{"ac", "lights", "socket", "other"}

func validKind(k string) bool {
	for _, x := range PowerKinds {
		if x == k {
			return true
		}
	}
	return false
}

// guessKind reads a device type from its name ("Room 101 AC", "Corridor lights").
func guessKind(name string) string {
	n := " " + strings.ToLower(name) + " "
	switch {
	case strings.Contains(n, " ac ") || strings.Contains(n, "air con") || strings.Contains(n, "aircon"):
		return "ac"
	case strings.Contains(n, "light") || strings.Contains(n, "lamp") || strings.Contains(n, "bulb"):
		return "lights"
	case strings.Contains(n, "socket") || strings.Contains(n, "plug"):
		return "socket"
	}
	return "other"
}

// PowerSettings choose which device types switch off at check-out.
type PowerSettings struct {
	CheckoutOff []string `json:"checkout_off"`
	AutoCorrect *bool    `json:"auto_correct,omitempty"`
	OffAfterMin *int     `json:"off_after_min,omitempty"` // minutes after a guest leaves; 0: the hotel PC's own
	CleaningMin *int     `json:"cleaning_min,omitempty"`  // minutes of cleaning power; 0: the hotel PC's own
	PriceKobo   *int64   `json:"price_kobo,omitempty"`    // what a kWh costs the hotel; 0: not given
}

func (h *Hotel) PowerSettings(ctx context.Context) (PowerSettings, error) {
	var raw string
	var correct bool
	var off, cleaning int
	var price int64
	err := h.db.QueryRowContext(ctx, `SELECT checkout_off, auto_correct, off_after_min, cleaning_min, price_kobo FROM power_settings WHERE id = 1`).
		Scan(&raw, &correct, &off, &cleaning, &price)
	s := PowerSettings{CheckoutOff: []string{}, AutoCorrect: &correct, OffAfterMin: &off, CleaningMin: &cleaning, PriceKobo: &price}
	for _, k := range strings.Split(raw, ",") {
		if validKind(k) {
			s.CheckoutOff = append(s.CheckoutOff, k)
		}
	}
	return s, err
}

func (h *Hotel) SetPowerSettings(ctx context.Context, s PowerSettings, by Actor) (PowerSettings, error) {
	seen := map[string]bool{}
	var kinds []string
	for _, k := range s.CheckoutOff {
		if !validKind(k) {
			return s, invalid("unknown device type %q", k)
		}
		if !seen[k] {
			seen[k] = true
			kinds = append(kinds, k)
		}
	}
	if s.OffAfterMin != nil && (*s.OffAfterMin < 1 || *s.OffAfterMin > 120) {
		return s, invalid("power can go off 1 to 120 minutes after a guest leaves")
	}
	if s.CleaningMin != nil && (*s.CleaningMin < 10 || *s.CleaningMin > 240) {
		return s, invalid("cleaning power can last 10 to 240 minutes")
	}
	if s.PriceKobo != nil && (*s.PriceKobo < 0 || *s.PriceKobo > 10_000_00) {
		return s, invalid("give the price of one unit (kWh) in naira, up to ₦10,000")
	}
	sort.Strings(kinds)
	s.CheckoutOff = kinds
	if s.CheckoutOff == nil {
		s.CheckoutOff = []string{}
	}
	return s, h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if _, err := tx.Exec(`UPDATE power_settings SET checkout_off = ?, auto_correct = COALESCE(?, auto_correct), off_after_min = COALESCE(?, off_after_min),
			cleaning_min = COALESCE(?, cleaning_min), price_kobo = COALESCE(?, price_kobo), updated_at = ? WHERE id = 1`,
			strings.Join(kinds, ","), s.AutoCorrect, s.OffAfterMin, s.CleaningMin, s.PriceKobo, ts(now)); err != nil {
			return err
		}
		if err := logChange(tx, now, "power_settings", 1); err != nil {
			return err
		}
		details := "switch off: " + strings.Join(kinds, ", ")
		if s.AutoCorrect != nil {
			details += fmt.Sprintf("; automatic correction: %t", *s.AutoCorrect)
		}
		if s.OffAfterMin != nil {
			details += fmt.Sprintf("; off after %d minutes", *s.OffAfterMin)
		}
		if s.CleaningMin != nil {
			details += fmt.Sprintf("; cleaning power %d minutes", *s.CleaningMin)
		}
		if s.PriceKobo != nil {
			details += fmt.Sprintf("; ₦%d.%02d a unit", *s.PriceKobo/100, *s.PriceKobo%100)
		}
		return h.auditTx(tx, now, by, "power_settings", "check-out", details)
	})
}

// CheckoutPowerForRoom lists the room's automatic devices of the types
// that switch off at check-out, with keys.
func (h *Hotel) CheckoutPowerForRoom(ctx context.Context, roomID int64) ([]PowerDevice, error) {
	s, err := h.PowerSettings(ctx)
	if err != nil {
		return nil, err
	}
	if len(s.CheckoutOff) == 0 {
		return []PowerDevice{}, nil
	}
	args := []any{roomID}
	marks := make([]string, len(s.CheckoutOff))
	for i, k := range s.CheckoutOff {
		marks[i] = "?"
		args = append(args, k)
	}
	return h.powerWhere(ctx, true, "p.room_id = ? AND p.auto = 1 AND p.must_stay_on = 0 AND p.kind IN ("+strings.Join(marks, ", ")+")", args...)
}

// RoomPowerDevices lists every device in a room, automatic or not, with keys.
func (h *Hotel) RoomPowerDevices(ctx context.Context, roomID int64) ([]PowerDevice, error) {
	return h.powerWhere(ctx, true, "p.room_id = ?", roomID)
}

// PowerSchedule switches a device on and off at the same hotel times each day.
type PowerSchedule struct {
	ID         int64  `json:"id"`
	DeviceID   int64  `json:"device_id"`
	DeviceName string `json:"device_name"`
	RoomNumber string `json:"room_number,omitempty"`
	OnAt       string `json:"on_at"`
	OffAt      string `json:"off_at"`
	Enabled    bool   `json:"enabled"`
	LastFired  string `json:"last_fired,omitempty"`
}

func (h *Hotel) SavePowerSchedule(ctx context.Context, s PowerSchedule, by Actor) (PowerSchedule, error) {
	if !validClock(s.OnAt) || !validClock(s.OffAt) {
		return s, invalid("times must look like 18:00")
	}
	if s.OnAt == s.OffAt {
		return s, invalid("the on and off times must be different")
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var stays bool
		if err := tx.QueryRow(`SELECT name, must_stay_on FROM power_devices WHERE id = ?`, s.DeviceID).Scan(&s.DeviceName, &stays); err == sql.ErrNoRows {
			return invalid("choose a device")
		} else if err != nil {
			return err
		}
		if stays && s.Enabled {
			return invalid("%s must always stay on, so it can't have times", s.DeviceName)
		}
		if s.ID == 0 {
			res, err := tx.Exec(`INSERT INTO power_schedules (device_id, on_at, off_at, enabled, updated_at) VALUES (?, ?, ?, ?, ?)`,
				s.DeviceID, s.OnAt, s.OffAt, s.Enabled, ts(now))
			if err != nil {
				return err
			}
			s.ID, _ = res.LastInsertId()
		} else {
			// A changed time starts afresh, so it can fire at its new time today.
			res, err := tx.Exec(`UPDATE power_schedules SET device_id = ?, on_at = ?, off_at = ?, enabled = ?, last_fired = '',
				updated_at = ? WHERE id = ?`, s.DeviceID, s.OnAt, s.OffAt, s.Enabled, ts(now), s.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		if err := logChange(tx, now, "power_schedules", s.ID); err != nil {
			return err
		}
		return h.auditTx(tx, now, by, "power_schedule", s.DeviceName, "on "+s.OnAt+", off "+s.OffAt)
	})
	return s, err
}

func (h *Hotel) DeletePowerSchedule(ctx context.Context, id int64, by Actor) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var name string
		if err := tx.QueryRow(`SELECT p.name FROM power_schedules s JOIN power_devices p ON p.id = s.device_id
			WHERE s.id = ?`, id).Scan(&name); err == sql.ErrNoRows {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM power_schedules WHERE id = ?`, id); err != nil {
			return err
		}
		if err := logDelete(tx, now, "power_schedules", id); err != nil {
			return err
		}
		return h.auditTx(tx, now, by, "power_schedule_removed", name, "")
	})
}

func (h *Hotel) ListPowerSchedules(ctx context.Context) ([]PowerSchedule, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT s.id, s.device_id, p.name, COALESCE(r.number, ''), s.on_at, s.off_at,
		s.enabled, s.last_fired FROM power_schedules s JOIN power_devices p ON p.id = s.device_id
		LEFT JOIN rooms r ON r.id = p.room_id ORDER BY s.on_at, p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerSchedule{}
	for rows.Next() {
		var s PowerSchedule
		if err := rows.Scan(&s.ID, &s.DeviceID, &s.DeviceName, &s.RoomNumber, &s.OnAt, &s.OffAt, &s.Enabled, &s.LastFired); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ScheduleAction is one switch a schedule asks for now.
type ScheduleAction struct {
	ScheduleID int64
	DeviceID   int64
	On         bool
	At         time.Time // the scheduled switch time (UTC)
}

// scheduleCatchUp is how late a missed switch is still made (for example
// after a power cut at the hotel). Older ones are skipped.
const scheduleCatchUp = 12 * time.Hour

// lastSwitch returns the most recent scheduled switch at or before now, in
// hotel time: today's or yesterday's on or off time.
func lastSwitch(s PowerSchedule, now time.Time, loc *time.Location) (time.Time, bool) {
	local := now.In(loc)
	var best time.Time
	var on bool
	for _, back := range []int{0, 1} {
		day := local.AddDate(0, 0, -back)
		for _, c := range []struct {
			at string
			on bool
		}{{s.OnAt, true}, {s.OffAt, false}} {
			hm, _ := time.Parse("15:04", c.at)
			t := time.Date(day.Year(), day.Month(), day.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
			if !t.After(local) && t.After(best) {
				best, on = t, c.on
			}
		}
	}
	return best.UTC(), on
}

// inWindow says whether the schedule wants the device on at now.
func inWindow(s PowerSchedule, now time.Time, loc *time.Location) bool {
	_, on := lastSwitch(s, now, loc)
	return on
}

// DueScheduleActions lists the switches the schedules ask for now: the
// latest scheduled switch, if it has not been acted on and is less than
// scheduleCatchUp old. Each switch is made once, so a device switched by
// hand in between is left alone until the next scheduled time.
func (h *Hotel) DueScheduleActions(ctx context.Context) ([]ScheduleAction, error) {
	list, err := h.ListPowerSchedules(ctx)
	if err != nil {
		return nil, err
	}
	now := h.now()
	var out []ScheduleAction
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		at, on := lastSwitch(s, now, h.Location)
		if now.Sub(at) > scheduleCatchUp {
			continue
		}
		if last, err := time.Parse(time.RFC3339, s.LastFired); err == nil && !at.After(last) {
			continue
		}
		out = append(out, ScheduleAction{ScheduleID: s.ID, DeviceID: s.DeviceID, On: on, At: at})
	}
	return out, nil
}

// MarkScheduleFired records that a scheduled switch was made.
func (h *Hotel) MarkScheduleFired(ctx context.Context, id int64, at time.Time) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if _, err := tx.Exec(`UPDATE power_schedules SET last_fired = ?, updated_at = ? WHERE id = ?`, ts(at), ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "power_schedules", id)
	})
}

// ScheduledOn lists devices whose schedule wants them on now, so power on
// in an empty room because of a schedule is not taken for tamper.
func (h *Hotel) ScheduledOn(ctx context.Context) (map[int64]bool, error) {
	list, err := h.ListPowerSchedules(ctx)
	if err != nil {
		return nil, err
	}
	now := h.now()
	out := map[int64]bool{}
	for _, s := range list {
		if s.Enabled && inWindow(s, now, h.Location) {
			out[s.DeviceID] = true
		}
	}
	return out, nil
}

// logDelete records that a replicated row was deleted, so the VPS copy
// deletes it too.
func logDelete(tx *sql.Tx, now time.Time, table string, id int64) error {
	if _, ok := replicated[table]; !ok {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO changes (entity, entity_id, op, data, created_at) VALUES (?, ?, 'delete', '{}', ?)`,
		table, id, ts(now))
	return err
}

// PowerResult is the outcome of switching one device in a group.
type PowerResult struct {
	DeviceID int64  `json:"device_id"`
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Kept     bool   `json:"kept,omitempty"` // left on purpose: it must stay on
	Error    string `json:"error,omitempty"`
}
