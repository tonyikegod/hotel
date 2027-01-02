package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// PowerDevice is a smart breaker or plug. LocalKey is only filled for the
// code that switches devices; API listings leave it empty.
type PowerDevice struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	RoomID        *int64 `json:"room_id"`
	RoomNumber    string `json:"room_number,omitempty"`
	DeviceID      string `json:"device_id"`
	LocalKey      string `json:"local_key,omitempty"`
	HasKey        bool   `json:"has_key"`
	IP            string `json:"ip"`
	Version       string `json:"version"`
	SwitchDP      string `json:"switch_dp"`
	Auto          bool   `json:"auto"`
	State         string `json:"state"`
	LastError     string `json:"last_error,omitempty"`
	LastSeen      string `json:"last_seen,omitempty"`
	Kind          string `json:"kind"`   // ac, lights, socket, other (T32)
	Health        string `json:"health"` // ok, unreachable (T31)
	OverrideUntil string `json:"override_until,omitempty"`
	OverrideOn    bool   `json:"override_on"`
	FailCount     int    `json:"fail_count"` // failed checks in a row
	// MustStayOn is equipment nothing here ever switches off: a fridge, a
	// fire alarm, medical equipment. It can't be automatic either.
	MustStayOn bool `json:"must_stay_on"`
}

var ipRe = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

// SavePowerDevice creates or updates a device. An empty LocalKey on update
// keeps the stored key.
func (h *Hotel) SavePowerDevice(ctx context.Context, d PowerDevice) (PowerDevice, error) {
	d.Name, d.DeviceID, d.IP = strings.TrimSpace(d.Name), strings.TrimSpace(d.DeviceID), strings.TrimSpace(d.IP)
	if d.Name == "" || d.DeviceID == "" {
		return d, invalid("name and device ID are required")
	}
	if d.IP != "" && !ipRe.MatchString(d.IP) {
		return d, invalid("IP address must look like 192.168.1.50")
	}
	if d.LocalKey != "" && len(d.LocalKey) != 16 {
		return d, invalid("the local key is 16 characters")
	}
	if d.Version == "" {
		d.Version = "3.5"
	}
	if d.Version != "3.5" && d.Version != "3.4" && d.Version != "3.3" {
		return d, invalid("supported protocol versions are 3.5, 3.4 and 3.3")
	}
	if d.SwitchDP == "" {
		d.SwitchDP = "1"
	}
	if d.RoomID != nil && *d.RoomID == 0 {
		d.RoomID = nil
	}
	if d.Kind == "" {
		d.Kind = guessKind(d.Name)
	}
	if !validKind(d.Kind) {
		return d, invalid("the device type must be AC, lights, socket or other")
	}
	if d.ID == 0 && mustStayOnByName(d.Name) {
		d.MustStayOn = true
	}
	if d.MustStayOn {
		d.Auto = false
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if d.ID == 0 {
			if d.LocalKey == "" {
				return invalid("the local key is required for a new device")
			}
			res, err := tx.Exec(`INSERT INTO power_devices (name, room_id, device_id, local_key, ip, version, switch_dp, auto, kind, must_stay_on, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.Name, nullable(d.RoomID), d.DeviceID, d.LocalKey, d.IP, d.Version, d.SwitchDP, d.Auto, d.Kind, d.MustStayOn, ts(now))
			if err != nil {
				if strings.Contains(err.Error(), "UNIQUE") {
					return invalid("that device is already added")
				}
				return err
			}
			d.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.Exec(`UPDATE power_devices SET name = ?, room_id = ?, device_id = ?, ip = ?, version = ?, switch_dp = ?,
				auto = ?, kind = ?, must_stay_on = ?, local_key = CASE WHEN ? = '' THEN local_key ELSE ? END, override_until='', updated_at = ? WHERE id = ?`,
				d.Name, nullable(d.RoomID), d.DeviceID, d.IP, d.Version, d.SwitchDP, d.Auto, d.Kind, d.MustStayOn, d.LocalKey, d.LocalKey, ts(now), d.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
			if d.MustStayOn { // a schedule would switch it off
				if err := pauseSchedules(tx, now, d.ID); err != nil {
					return err
				}
			}
		}
		return logChange(tx, now, "power_devices", d.ID)
	})
	d.LocalKey = ""
	return d, err
}

const powerSelect = `SELECT p.id, p.name, p.room_id, COALESCE(r.number, ''), p.device_id, p.local_key, p.ip, p.version,
	p.switch_dp, p.auto, p.state, p.last_error, p.last_seen, p.health, p.fail_count, p.kind, p.override_until, p.override_on, p.must_stay_on FROM power_devices p LEFT JOIN rooms r ON r.id = p.room_id`

func (h *Hotel) powerWhere(ctx context.Context, withKeys bool, where string, args ...any) ([]PowerDevice, error) {
	rows, err := h.db.QueryContext(ctx, powerSelect+" WHERE "+where+" ORDER BY r.number, p.name", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerDevice{}
	for rows.Next() {
		var d PowerDevice
		var room sql.NullInt64
		if err := rows.Scan(&d.ID, &d.Name, &room, &d.RoomNumber, &d.DeviceID, &d.LocalKey, &d.IP, &d.Version,
			&d.SwitchDP, &d.Auto, &d.State, &d.LastError, &d.LastSeen, &d.Health, &d.FailCount, &d.Kind, &d.OverrideUntil, &d.OverrideOn, &d.MustStayOn); err != nil {
			return nil, err
		}
		if room.Valid {
			d.RoomID = &room.Int64
		}
		d.HasKey = d.LocalKey != ""
		if !withKeys {
			d.LocalKey = ""
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListPowerDevices lists devices without their keys.
func (h *Hotel) ListPowerDevices(ctx context.Context) ([]PowerDevice, error) {
	return h.powerWhere(ctx, false, "1 = 1")
}

// PowerDevice loads one device with its key (for switching).
func (h *Hotel) PowerDeviceWithKey(ctx context.Context, id int64) (PowerDevice, error) {
	list, err := h.powerWhere(ctx, true, "p.id = ?", id)
	if err != nil {
		return PowerDevice{}, err
	}
	if len(list) == 0 {
		return PowerDevice{}, ErrNotFound
	}
	return list[0], nil
}

// AutoPowerForRoom lists a room's automatic devices, with keys.
func (h *Hotel) AutoPowerForRoom(ctx context.Context, roomID int64) ([]PowerDevice, error) {
	return h.powerWhere(ctx, true, "p.room_id = ? AND p.auto = 1", roomID)
}

// VacantRoomPower lists automatic devices in rooms nobody is checked into.
func (h *Hotel) VacantRoomPower(ctx context.Context) ([]PowerDevice, error) {
	return h.powerWhere(ctx, true, `p.auto = 1 AND p.room_id IS NOT NULL AND NOT EXISTS
		(SELECT 1 FROM bookings b WHERE b.room_id = p.room_id AND b.status = 'checked_in')`)
}

// RecordPower stores the result of switching or checking a device.
func (h *Hotel) RecordPower(ctx context.Context, id int64, state, errMsg string) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		return h.recordPowerTx(tx, h.now(), id, state, errMsg)
	})
}

// ObservePower saves a monitor result only if the device has not been edited
// or updated since the probe started. Unchanged healthy readings are coalesced
// into a one-minute heartbeat; failures and recovery are always persisted.
func (h *Hotel) ObservePower(ctx context.Context, d PowerDevice, state, errMsg string) error {
	// A recent matching snapshot needs neither a write transaction nor a
	// replication wake-up. If a concurrent change won, the next round sees it.
	if freshPowerObservation(h.now(), d, state, errMsg) {
		return nil
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		var current PowerDevice
		err := tx.QueryRow(`SELECT device_id, local_key, ip, version, switch_dp, state,
			last_error, last_seen, health, fail_count FROM power_devices WHERE id = ?`, d.ID).
			Scan(&current.DeviceID, &current.LocalKey, &current.IP, &current.Version, &current.SwitchDP,
				&current.State, &current.LastError, &current.LastSeen, &current.Health, &current.FailCount)
		if err == sql.ErrNoRows {
			return nil // removed during the probe
		}
		if err != nil {
			return err
		}
		if current.DeviceID != d.DeviceID || current.LocalKey != d.LocalKey ||
			current.IP != d.IP || current.Version != d.Version || current.SwitchDP != d.SwitchDP ||
			current.State != d.State || current.LastError != d.LastError || current.LastSeen != d.LastSeen ||
			current.Health != d.Health || current.FailCount != d.FailCount {
			return nil // a newer observation, switch or device edit won
		}
		if freshPowerObservation(now, current, state, errMsg) {
			return nil
		}
		return h.recordPowerTx(tx, now, d.ID, state, errMsg)
	})
}

func freshPowerObservation(now time.Time, d PowerDevice, state, errMsg string) bool {
	if errMsg != "" || d.State != state || d.Health != "ok" || d.FailCount != 0 || d.LastError != "" {
		return false
	}
	seen, err := time.Parse(time.RFC3339, d.LastSeen)
	return err == nil && !now.Before(seen) && now.Sub(seen) < time.Minute
}

func (h *Hotel) recordPowerTx(tx *sql.Tx, now time.Time, id int64, state, errMsg string) error {
	seen := ""
	if errMsg == "" {
		seen = ts(now)
	}
	// Health and incidents (T31): unreachable after 3 failures in a row,
	// tamper resolved when the power is seen off.
	if err := h.recordHealth(tx, now, id, state, errMsg); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE power_devices SET state = CASE WHEN ? = '' THEN state ELSE ? END, last_error = ?,
		last_seen = CASE WHEN ? = '' THEN last_seen ELSE ? END, updated_at = ? WHERE id = ?`,
		state, state, errMsg, seen, seen, ts(now), id); err != nil {
		return err
	}
	return logChange(tx, now, "power_devices", id)
}

// ImportTuyaDevices reads the devices.json written by the tinytuya wizard and
// adds or updates each device. A room number in the device name (e.g.
// "Room 101 breaker") links the device to that room.
func (h *Hotel) ImportTuyaDevices(ctx context.Context, raw []byte) (added, updated int, err error) {
	var list []struct {
		Name    string `json:"name"`
		ID      string `json:"id"`
		Key     string `json:"key"`
		IP      string `json:"ip"`
		Version any    `json:"version"`
		Mapping map[string]struct {
			Code string `json:"code"`
		} `json:"mapping"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return 0, 0, invalid("that is not a tinytuya devices.json file")
	}
	rooms, err := h.ListRooms(ctx)
	if err != nil {
		return 0, 0, err
	}
	existing, err := h.powerWhere(ctx, false, "1 = 1")
	if err != nil {
		return 0, 0, err
	}
	byDevice := map[string]PowerDevice{}
	for _, d := range existing {
		byDevice[d.DeviceID] = d
	}
	numRe := regexp.MustCompile(`\b\d{2,4}[A-Za-z]?\b`)
	for _, it := range list {
		if it.ID == "" || it.Key == "" {
			continue
		}
		version := strings.Trim(strings.TrimSpace(anyString(it.Version)), "v")
		if version == "" {
			version = "3.5"
		}
		dp := "1"
		for _, want := range []string{"switch_1", "switch", "switch_led"} {
			for k, m := range it.Mapping {
				if strings.EqualFold(m.Code, want) && dp == "1" {
					dp = k
				}
			}
		}
		d := PowerDevice{Name: it.Name, DeviceID: it.ID, LocalKey: it.Key, IP: it.IP, Version: version, SwitchDP: dp, Auto: true}
		if d.Name == "" {
			d.Name = it.ID
		}
		if old, ok := byDevice[it.ID]; ok {
			d.ID, d.RoomID, d.Auto, d.Kind, d.MustStayOn = old.ID, old.RoomID, old.Auto, old.Kind, old.MustStayOn // keep what staff set
			if d.IP == "" {
				d.IP = old.IP
			}
		} else {
			for _, num := range numRe.FindAllString(it.Name, -1) {
				for _, r := range rooms {
					if strings.EqualFold(r.Number, num) {
						id := r.ID
						d.RoomID = &id
					}
				}
			}
		}
		if _, err := h.SavePowerDevice(ctx, d); err != nil {
			return added, updated, errors.Join(invalid("device %s: %v", it.Name, err))
		}
		if d.ID == 0 {
			added++
		} else {
			updated++
		}
	}
	return added, updated, nil
}

func anyString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strings.TrimRight(strings.TrimRight(strconvF(x), "0"), ".")
	}
	return ""
}
