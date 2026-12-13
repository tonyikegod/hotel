package hotel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

func strconvF(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// PowerDevice is a smart breaker or plug. LocalKey is only filled for the
// code that switches devices; API listings leave it empty.
type PowerDevice struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	RoomID     *int64 `json:"room_id"`
	RoomNumber string `json:"room_number,omitempty"`
	DeviceID   string `json:"device_id"`
	LocalKey   string `json:"local_key,omitempty"`
	HasKey     bool   `json:"has_key"`
	IP         string `json:"ip"`
	Version    string `json:"version"`
	SwitchDP   string `json:"switch_dp"`
	Auto       bool   `json:"auto"`
	State      string `json:"state"`
	LastError  string `json:"last_error,omitempty"`
	LastSeen   string `json:"last_seen,omitempty"`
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
	if d.Version != "3.5" && d.Version != "3.3" {
		return d, invalid("supported protocol versions are 3.5 and 3.3")
	}
	if d.SwitchDP == "" {
		d.SwitchDP = "1"
	}
	if d.RoomID != nil && *d.RoomID == 0 {
		d.RoomID = nil
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if d.ID == 0 {
			if d.LocalKey == "" {
				return invalid("the local key is required for a new device")
			}
			res, err := tx.Exec(`INSERT INTO power_devices (name, room_id, device_id, local_key, ip, version, switch_dp, auto, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, d.Name, nullable(d.RoomID), d.DeviceID, d.LocalKey, d.IP, d.Version, d.SwitchDP, d.Auto, ts(now))
			if err != nil {
				if strings.Contains(err.Error(), "UNIQUE") {
					return invalid("that device is already added")
				}
				return err
			}
			d.ID, _ = res.LastInsertId()
		} else {
			res, err := tx.Exec(`UPDATE power_devices SET name = ?, room_id = ?, device_id = ?, ip = ?, version = ?, switch_dp = ?,
				auto = ?, local_key = CASE WHEN ? = '' THEN local_key ELSE ? END, updated_at = ? WHERE id = ?`,
				d.Name, nullable(d.RoomID), d.DeviceID, d.IP, d.Version, d.SwitchDP, d.Auto, d.LocalKey, d.LocalKey, ts(now), d.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return logChange(tx, now, "power_devices", d.ID)
	})
	d.LocalKey = ""
	return d, err
}

const powerSelect = `SELECT p.id, p.name, p.room_id, COALESCE(r.number, ''), p.device_id, p.local_key, p.ip, p.version,
	p.switch_dp, p.auto, p.state, p.last_error, p.last_seen FROM power_devices p LEFT JOIN rooms r ON r.id = p.room_id`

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
			&d.SwitchDP, &d.Auto, &d.State, &d.LastError, &d.LastSeen); err != nil {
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
		now := h.now()
		seen := ""
		if errMsg == "" {
			seen = ts(now)
		}
		var before, name, room string
		if err := tx.QueryRow(`SELECT p.last_error, p.name, COALESCE(r.number, '') FROM power_devices p
			LEFT JOIN rooms r ON r.id = p.room_id WHERE p.id = ?`, id).Scan(&before, &name, &room); err != nil {
			return err
		}
		if before == "" && errMsg != "" { // it answered last time and does not now
			if err := h.event(tx, now, EventDeviceUnreachable, name, roomLabel(room)+errMsg); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE power_devices SET state = CASE WHEN ? = '' THEN state ELSE ? END, last_error = ?,
			last_seen = CASE WHEN ? = '' THEN last_seen ELSE ? END, updated_at = ? WHERE id = ?`,
			state, state, errMsg, seen, seen, ts(now), id); err != nil {
			return err
		}
		return logChange(tx, now, "power_devices", id)
	})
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
			d.ID, d.RoomID, d.Auto = old.ID, old.RoomID, old.Auto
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
