package hotel

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

// Power incidents, the cleaning allowance and device health (T31).
//
// - Tamper: power on in an empty room with no cleaning allowance running.
//   The incident is opened once and its alert sent once; it is resolved when
//   the power goes off, a guest checks in, or staff resolve it.
// - Unreachable: a device that fails UnreachableAfter checks in a row. Opened
//   and alerted once, resolved when the device answers again.
// - Cleaning allowance: housekeeping switches an empty room's power on for a
//   while; it goes off by itself. Switching it on again after that is tamper.
//
// Incidents are stored, so a restart of the hotel PC never alerts again for
// an incident that is still open.

// UnreachableAfter is how many failed checks in a row make a device unreachable.
const UnreachableAfter = 3

// PowerIncident is one tamper or unreachable incident.
type PowerIncident struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // tamper, unreachable
	DeviceID   int64  `json:"device_id"`
	DeviceName string `json:"device_name"`
	RoomNumber string `json:"room_number,omitempty"`
	Details    string `json:"details"`
	OpenedAt   string `json:"opened_at"`
	ResolvedAt string `json:"resolved_at,omitempty"`
	ResolvedBy string `json:"resolved_by,omitempty"`
	Note       string `json:"note,omitempty"`
}

// openIncident opens an incident unless one of that kind is already open for
// the device. It returns true if it opened one (and then sends the alert).
func (h *Hotel) openIncident(tx *sql.Tx, now time.Time, kind string, deviceID int64, details string) (bool, error) {
	return h.openIncidentQuietly(tx, now, false, kind, deviceID, details)
}

// openIncidentQuietly records the incident; when quiet, nobody is told of it
// by itself, because they were told of the whole site (siteSilence).
func (h *Hotel) openIncidentQuietly(tx *sql.Tx, now time.Time, quiet bool, kind string, deviceID int64, details string) (bool, error) {
	var name, room string
	var roomID sql.NullInt64
	if err := tx.QueryRow(`SELECT p.name, p.room_id, COALESCE(r.number, '') FROM power_devices p
		LEFT JOIN rooms r ON r.id = p.room_id WHERE p.id = ?`, deviceID).Scan(&name, &roomID, &room); err != nil {
		return false, err
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO power_incidents (kind, device_id, room_id, details, opened_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, kind, deviceID, roomID, details, ts(now), ts(now))
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil // already open: no second alert
	}
	id, _ := res.LastInsertId()
	if err := logChange(tx, now, "power_incidents", id); err != nil {
		return false, err
	}
	if quiet {
		return true, nil
	}
	switch kind {
	case "tamper":
		subject := name
		if room != "" {
			subject = "Room " + room
		}
		err = h.event(tx, now, EventPowerTamper, subject, details)
	case "unreachable":
		err = h.event(tx, now, EventDeviceUnreachable, name, roomLabel(room)+details)
	}
	return true, err
}

// resolveIncidents closes the open incidents matching where.
func resolveIncidents(tx *sql.Tx, now time.Time, by, note, where string, args ...any) (int, error) {
	rows, err := tx.Query(`SELECT id FROM power_incidents WHERE resolved_at = '' AND `+where, args...)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE power_incidents SET resolved_at = ?, resolved_by = ?, note = ?, updated_at = ?
			WHERE id = ? AND resolved_at = ''`, ts(now), by, note, ts(now), id); err != nil {
			return 0, err
		}
		if err := logChange(tx, now, "power_incidents", id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

// OpenTamper opens a tamper incident for a device that is on in an empty
// room, unless one is already open. It returns true if it opened one.
func (h *Hotel) OpenTamper(ctx context.Context, deviceID int64, details string) (bool, error) {
	var opened bool
	err := h.write(ctx, func(tx *sql.Tx) error {
		var ack bool
		if err := tx.QueryRow(`SELECT tamper_ack FROM power_devices WHERE id = ?`, deviceID).Scan(&ack); err != nil {
			return err
		}
		if ack { // staff already dealt with it, and the power has not been off since
			return nil
		}
		var err error
		opened, err = h.openIncident(tx, h.now(), "tamper", deviceID, details)
		return err
	})
	return opened, err
}

// ResolveRoomTamper closes a room's tamper incidents (a guest checked in).
func (h *Hotel) ResolveRoomTamper(ctx context.Context, roomID int64, by string) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		_, err := resolveIncidents(tx, h.now(), by, "", "kind = 'tamper' AND room_id = ?", roomID)
		return err
	})
}

// ResolvePowerIncident is staff closing an incident from the Power page.
func (h *Hotel) ResolvePowerIncident(ctx context.Context, id int64, by Actor, note string) error {
	note = strings.TrimSpace(note)
	if len(note) > 300 {
		return invalid("keep the note under 300 characters")
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		var kind string
		var device int64
		if err := tx.QueryRow(`SELECT kind, device_id FROM power_incidents WHERE id = ?`, id).Scan(&kind, &device); err == sql.ErrNoRows {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		n, err := resolveIncidents(tx, h.now(), by.Name, note, "id = ?", id)
		if err != nil {
			return err
		}
		if n == 0 {
			return &Error{"bad_state", "that incident is already resolved"}
		}
		if kind == "tamper" { // do not reopen it while the power stays on
			if _, err := tx.Exec(`UPDATE power_devices SET tamper_ack = 1 WHERE id = ?`, device); err != nil {
				return err
			}
			if err := logChange(tx, h.now(), "power_devices", device); err != nil {
				return err
			}
		}
		return h.auditTx(tx, h.now(), by, "power_incident_resolved", "incident "+itoa(id), note)
	})
}

const (
	incidentCols = `SELECT i.id, i.kind, i.device_id, p.name, COALESCE(r.number, ''), i.details,
		i.opened_at, i.resolved_at, i.resolved_by, i.note`
	incidentFrom = `FROM power_incidents i
		JOIN power_devices p ON p.id = i.device_id LEFT JOIN rooms r ON r.id = i.room_id`
)

func scanIncident(rows *sql.Rows) (i PowerIncident, err error) {
	err = rows.Scan(&i.ID, &i.Kind, &i.DeviceID, &i.DeviceName, &i.RoomNumber, &i.Details,
		&i.OpenedAt, &i.ResolvedAt, &i.ResolvedBy, &i.Note)
	return i, err
}

// ListPowerIncidents lists open incidents first, then the most recent
// resolved ones.
func (h *Hotel) ListPowerIncidents(ctx context.Context, limit int) ([]PowerIncident, error) {
	rows, err := h.db.QueryContext(ctx, incidentCols+` `+incidentFrom+`
		ORDER BY i.resolved_at != '', i.opened_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerIncident{}
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// PastIncidentsPage is every resolved incident, newest first (T105).
func (h *Hotel) PastIncidentsPage(ctx context.Context, page, size int) (Paged[PowerIncident], error) {
	return onePage(ctx, h.db, incidentCols, incidentFrom, `i.resolved_at != ''`, `i.opened_at DESC, i.id DESC`, nil, page, size, scanIncident)
}

// PowerAllowance is a cleaning allowance: power on in an empty room for a while.
type PowerAllowance struct {
	ID         int64  `json:"id"`
	RoomID     int64  `json:"room_id"`
	RoomNumber string `json:"room_number"`
	StartedAt  string `json:"started_at"`
	EndsAt     string `json:"ends_at"`
	StartedBy  string `json:"started_by"`
}

// StartCleaning starts a cleaning allowance for an empty room. The caller
// switches the power on, and off again when it ends.
func (h *Hotel) StartCleaning(ctx context.Context, roomID int64, by Actor, length time.Duration) (PowerAllowance, error) {
	var a PowerAllowance
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if err := tx.QueryRow(`SELECT number FROM rooms WHERE id = ?`, roomID).Scan(&a.RoomNumber); err == sql.ErrNoRows {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		var busy int
		tx.QueryRow(`SELECT COUNT(*) FROM bookings WHERE room_id = ? AND status = 'checked_in'`, roomID).Scan(&busy)
		if busy > 0 {
			return &Error{"bad_state", "a guest is checked into this room, so its power is already on"}
		}
		var running int
		tx.QueryRow(`SELECT COUNT(*) FROM power_allowances WHERE room_id = ? AND ended_at = ''`, roomID).Scan(&running)
		if running > 0 {
			return &Error{"bad_state", "cleaning power is already on for this room"}
		}
		a.RoomID, a.StartedAt, a.EndsAt, a.StartedBy = roomID, ts(now), ts(now.Add(length)), by.Name
		res, err := tx.Exec(`INSERT INTO power_allowances (room_id, started_at, ends_at, started_by, updated_at)
			VALUES (?, ?, ?, ?, ?)`, roomID, a.StartedAt, a.EndsAt, by.Name, ts(now))
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		if err := logChange(tx, now, "power_allowances", a.ID); err != nil {
			return err
		}
		// Power switched on for cleaning is not tamper.
		if _, err := resolveIncidents(tx, now, by.Name, "cleaning power started", "kind = 'tamper' AND room_id = ?", roomID); err != nil {
			return err
		}
		return h.auditTx(tx, now, by, "power_cleaning", "room "+a.RoomNumber, "until "+now.Add(length).In(h.Location).Format("15:04"))
	})
	return a, err
}

// CleaningRooms returns the rooms with a cleaning allowance that has not
// ended yet. It ends when the hotel PC switches the power off, so the
// power is never counted as tamper before then.
func (h *Hotel) CleaningRooms(ctx context.Context) (map[int64]bool, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT room_id FROM power_allowances WHERE ended_at = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out[id] = true
	}
	return out, rows.Err()
}

// RunningAllowances lists allowances not yet ended (running or overdue).
func (h *Hotel) RunningAllowances(ctx context.Context) ([]PowerAllowance, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT a.id, a.room_id, r.number, a.started_at, a.ends_at, a.started_by
		FROM power_allowances a JOIN rooms r ON r.id = a.room_id WHERE a.ended_at = '' ORDER BY a.ends_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PowerAllowance{}
	for rows.Next() {
		var a PowerAllowance
		if err := rows.Scan(&a.ID, &a.RoomID, &a.RoomNumber, &a.StartedAt, &a.EndsAt, &a.StartedBy); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// EndAllowance marks an allowance ended. It returns false if it already was.
func (h *Hotel) EndAllowance(ctx context.Context, id int64) (bool, error) {
	var ended bool
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		res, err := tx.Exec(`UPDATE power_allowances SET ended_at = ?, updated_at = ? WHERE id = ? AND ended_at = ''`, ts(now), ts(now), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		ended = true
		return logChange(tx, now, "power_allowances", id)
	})
	return ended, err
}

// recordHealth updates a device's health after a check or a switch, inside
// RecordPower's transaction: fail_count counts failures in a row.
func (h *Hotel) recordHealth(tx *sql.Tx, now time.Time, id int64, state, errMsg string) error {
	var fails int
	var health string
	if err := tx.QueryRow(`SELECT fail_count, health FROM power_devices WHERE id = ?`, id).Scan(&fails, &health); err != nil {
		return err
	}
	if errMsg != "" {
		fails++
		if _, err := tx.Exec(`UPDATE power_devices SET fail_count = ? WHERE id = ?`, fails, id); err != nil {
			return err
		}
		if fails >= UnreachableAfter && health != "unreachable" {
			if _, err := tx.Exec(`UPDATE power_devices SET health = 'unreachable' WHERE id = ?`, id); err != nil {
				return err
			}
			many, err := h.siteSilence(tx, now)
			if err != nil {
				return err
			}
			_, err = h.openIncidentQuietly(tx, now, many, "unreachable", id, "did not answer "+itoa(int64(fails))+" checks in a row: "+errMsg)
			return err
		}
		return nil
	}
	if _, err := tx.Exec(`UPDATE power_devices SET fail_count = 0, health = 'ok' WHERE id = ?`, id); err != nil {
		return err
	}
	if n, err := resolveIncidents(tx, now, "device answered again", "", "kind = 'unreachable' AND device_id = ?", id); err != nil {
		return err
	} else if n > 0 {
		// Hundreds that come back together are told once.
		var since string
		if err := tx.QueryRow(`SELECT many_since FROM power_settings WHERE id = 1`).Scan(&since); err != nil {
			return err
		}
		if since != "" {
			if _, err := h.siteSilence(tx, now); err != nil {
				return err
			}
			return h.afterOff(tx, now, id, state)
		}
		var name string
		if err := tx.QueryRow(`SELECT name FROM power_devices WHERE id = ?`, id).Scan(&name); err != nil {
			return err
		}
		if err := h.notify(tx, now, NotePower, "Power device responding again: "+name,
			"Communication restored. This does not verify the hotel's mains supply.", "#/power", ""); err != nil {
			return err
		}
	}
	return h.afterOff(tx, now, id, state)
}

// afterOff closes what ends when a device is seen off.
func (h *Hotel) afterOff(tx *sql.Tx, now time.Time, id int64, state string) error {
	if state == "off" {
		if _, err := tx.Exec(`UPDATE power_devices SET tamper_ack = 0 WHERE id = ?`, id); err != nil {
			return err
		}
		if _, err := resolveIncidents(tx, now, "power went off", "", "kind = 'tamper' AND device_id = ?", id); err != nil {
			return err
		}
	}
	return nil
}

// auditTx records an activity-log entry inside an existing write.
func (h *Hotel) auditTx(tx *sql.Tx, now time.Time, by Actor, action, subject, details string) error {
	res, err := tx.Exec(`INSERT INTO audit_log (staff_id, staff_name, action, subject, details, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, by.ID, by.Name, action, subject, details, ts(now))
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	return logChange(tx, now, "audit_log", id)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// PowerDevicesWithKeys lists every device with its key, for the hotel PC's
// checks. Never return this from an API.
func (h *Hotel) PowerDevicesWithKeys(ctx context.Context) ([]PowerDevice, error) {
	return h.powerWhere(ctx, true, "1 = 1")
}

// RoomOccupied says whether a guest is checked into the room.
func (h *Hotel) RoomOccupied(ctx context.Context, roomID int64) (bool, error) {
	var n int
	err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM bookings WHERE room_id = ? AND status = 'checked_in'`, roomID).Scan(&n)
	return n > 0, err
}
