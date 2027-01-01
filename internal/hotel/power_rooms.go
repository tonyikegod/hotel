package hotel

import (
	"context"
	"database/sql"
	"time"
)

// The Room power screen in one answer (#272): what each room's power does
// now, what it should do, and why, so the screen can say it in plain words.
// It names no address, device number or key.

// readingOld is when a reading no longer says what the power does now.
const readingOld = 5 * time.Minute

// offAfterUsual is how long after a guest leaves the power goes off when the
// hotel has chosen nothing.
const offAfterUsual = 2 * time.Minute

// PowerRoom is a room, or the shared places when ID is 0.
type PowerRoom struct {
	ID            int64  `json:"id"`
	Number        string `json:"number,omitempty"`
	Guest         bool   `json:"guest"` // somebody is checked in
	CleaningID    int64  `json:"cleaning_id,omitempty"`
	CleaningUntil string `json:"cleaning_until,omitempty"`
	CleaningBy    string `json:"cleaning_by,omitempty"`
	// OffAt is when the power goes off by itself after the last guest left,
	// while that is still to come.
	OffAt   string        `json:"off_at,omitempty"`
	Devices []PowerSwitch `json:"devices"`
}

// PowerSwitch is one thing that can be switched.
type PowerSwitch struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	State string `json:"state"` // on, off, or unknown: never seen
	Seen  string `json:"seen,omitempty"`
	// Fresh: the switch itself said so in the last minutes. Otherwise State is
	// only what it was when last heard.
	Fresh      bool `json:"fresh"`
	Silent     bool `json:"silent"` // it has stopped answering
	Auto       bool `json:"auto"`
	MustStayOn bool `json:"must_stay_on"`
	// Want is what it should be now: on, off, or empty when nobody decides.
	Want        string `json:"want,omitempty"`
	ByHandUntil string `json:"by_hand_until,omitempty"`
}

// PowerRooms lists the rooms that have switches, in order, then the shared
// places.
func (h *Hotel) PowerRooms(ctx context.Context) ([]PowerRoom, error) {
	devices, err := h.powerWhere(ctx, false, "1 = 1")
	if err != nil {
		return nil, err
	}
	out := []PowerRoom{}
	if len(devices) == 0 {
		return out, nil
	}
	settings, err := h.PowerSettings(ctx)
	if err != nil {
		return nil, err
	}
	off := map[string]bool{}
	for _, k := range settings.CheckoutOff {
		off[k] = true
	}
	guests, err := h.roomsWithGuests(ctx)
	if err != nil {
		return nil, err
	}
	running, err := h.RunningAllowances(ctx)
	if err != nil {
		return nil, err
	}
	cleaning := map[int64]PowerAllowance{}
	for _, a := range running {
		cleaning[a.RoomID] = a
	}
	now := h.now()
	wait := offAfterUsual
	if *settings.OffAfterMin > 0 {
		wait = time.Duration(*settings.OffAfterMin) * time.Minute
	}
	left, err := h.leftSince(ctx, now.Add(-wait))
	if err != nil {
		return nil, err
	}
	at := map[int64]int{}
	shared := PowerRoom{Devices: []PowerSwitch{}}
	for _, d := range devices {
		s := PowerSwitch{ID: d.ID, Name: d.Name, Kind: d.Kind, State: d.State, Seen: d.LastSeen, Silent: d.Health == "unreachable", Auto: d.Auto, MustStayOn: d.MustStayOn}
		if seen, err := time.Parse(time.RFC3339, d.LastSeen); err == nil {
			s.Fresh = now.Sub(seen) < readingOld && d.LastError == ""
		}
		byHand := h.ActivePowerOverride(d)
		if byHand {
			s.ByHandUntil = d.OverrideUntil
		}
		if d.RoomID == nil {
			if d.MustStayOn {
				s.Want = "on"
			}
			shared.Devices = append(shared.Devices, s)
			continue
		}
		i, ok := at[*d.RoomID]
		if !ok {
			i = len(out)
			at[*d.RoomID] = i
			r := PowerRoom{ID: *d.RoomID, Number: d.RoomNumber, Guest: guests[*d.RoomID]}
			if t, ok := left[r.ID]; ok && !r.Guest {
				r.OffAt = ts(t.Add(wait))
			}
			if a, ok := cleaning[r.ID]; ok {
				r.CleaningID, r.CleaningUntil, r.CleaningBy = a.ID, a.EndsAt, a.StartedBy
			}
			out = append(out, r)
		}
		r := &out[i]
		switch {
		case d.MustStayOn:
			s.Want = "on"
		case byHand:
			s.Want = onOff(d.OverrideOn)
		case !d.Auto:
		case r.Guest || r.CleaningID != 0:
			s.Want = "on"
		case off[d.Kind]:
			s.Want = "off"
		}
		r.Devices = append(r.Devices, s)
	}
	if len(shared.Devices) > 0 {
		out = append(out, shared)
	}
	return out, nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (h *Hotel) roomsWithGuests(ctx context.Context) (map[int64]bool, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT DISTINCT room_id FROM bookings WHERE status = 'checked_in'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// leftSince is when the last guest left each room, if that was after a time.
func (h *Hotel) leftSince(ctx context.Context, after time.Time) (map[int64]time.Time, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT room_id, MAX(checked_out_at) FROM bookings WHERE status = 'checked_out' AND checked_out_at > ? GROUP BY room_id`, ts(after))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			out[id] = t
		}
	}
	return out, rows.Err()
}

// MoreCleaning makes running cleaning power last longer from now.
func (h *Hotel) MoreCleaning(ctx context.Context, roomID int64, by Actor, length time.Duration) (PowerAllowance, error) {
	running, err := h.RunningAllowances(ctx)
	if err != nil {
		return PowerAllowance{}, err
	}
	for _, a := range running {
		if a.RoomID != roomID {
			continue
		}
		return a, h.write(ctx, func(tx *sql.Tx) error {
			now := h.now()
			a.EndsAt = ts(now.Add(length))
			res, err := tx.Exec(`UPDATE power_allowances SET ends_at = ?, updated_at = ? WHERE id = ? AND ended_at = ''`, a.EndsAt, ts(now), a.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return errNoCleaning
			}
			if err := logChange(tx, now, "power_allowances", a.ID); err != nil {
				return err
			}
			return h.auditTx(tx, now, by, "power_cleaning", "room "+a.RoomNumber, "longer, until "+now.Add(length).In(h.Location).Format("15:04"))
		})
	}
	return PowerAllowance{}, errNoCleaning
}

var errNoCleaning = &Error{Code: "bad_state", Msg: "cleaning power is not on for this room"}

// RunningCleaning is a room's cleaning power, if it is on.
func (h *Hotel) RunningCleaning(ctx context.Context, roomID int64) (PowerAllowance, error) {
	running, err := h.RunningAllowances(ctx)
	if err != nil {
		return PowerAllowance{}, err
	}
	for _, a := range running {
		if a.RoomID == roomID {
			return a, nil
		}
	}
	return PowerAllowance{}, errNoCleaning
}
