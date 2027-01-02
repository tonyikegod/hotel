package hotel

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Tuya plug metering profile. Missing data is different from a zero reading.
func meter(dps map[string]any, dp string, scale float64) *float64 {
	n, ok := dps[dp].(float64)
	if !ok || n < 0 || n > 1e8 {
		return nil
	}
	n /= scale
	return &n
}

const mostWatts = 30_000

// RecordEnergy uses the previous observed power only over short gaps. Never
// extrapolate over outages, across a reassignment or onto a closed day.
func (h *Hotel) RecordEnergy(ctx context.Context, d PowerDevice, dps map[string]any) error {
	if d.RoomID == nil {
		return nil
	}
	w, v, a := meter(dps, "19", 10), meter(dps, "20", 10), meter(dps, "18", 1000)
	if w != nil && *w > mostWatts { // no hotel room uses this much: a wrong reading
		w = nil
	}
	if w == nil && v == nil && a == nil {
		return nil
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if err := h.dayOpen(tx, now); err != nil {
			return err
		}
		day := now.In(h.Location).Format(dateLayout)
		var roomID sql.NullInt64
		if err := tx.QueryRow("SELECT room_id FROM power_devices WHERE id=? AND device_id=?", d.ID, d.DeviceID).Scan(&roomID); err != nil {
			return err
		}
		if !roomID.Valid || roomID.Int64 != *d.RoomID {
			return nil
		}
		var previous string
		var oldRoom int64
		var power sql.NullFloat64
		delta := 0.0
		err := tx.QueryRow(`SELECT room_id,updated_at,watts FROM room_energy WHERE device_id=? ORDER BY updated_at DESC,id DESC LIMIT 1`, d.ID).Scan(&oldRoom, &previous, &power)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && oldRoom == *d.RoomID && power.Valid {
			start, err := time.Parse(time.RFC3339, previous)
			if err != nil {
				return err
			}
			if now.After(start) && now.Sub(start) <= 30*time.Minute {
				midnight, _ := time.ParseInLocation(dateLayout, day, h.Location)
				if start.Before(midnight) {
					if h.dayOpen(tx, start) == nil {
						_, err = tx.Exec(`UPDATE room_energy SET kwh=kwh+?,updated_at=? WHERE room_id=? AND device_id=? AND day=?`, midnight.Sub(start).Hours()*power.Float64/1000, ts(midnight.Add(-time.Second)), oldRoom, d.ID, addDays(day, -1))
						if err != nil {
							return err
						}
						if err = logEnergy(tx, now, addDays(day, -1), oldRoom, d.ID); err != nil {
							return err
						}
					}
					start = midnight
				}
				delta = now.Sub(start).Hours() * power.Float64 / 1000
			}
		}
		_, err = tx.Exec(`INSERT INTO room_energy(room_id,device_id,day,kwh,watts,volts,amps,updated_at) VALUES(?,?,?,?,?,?,?,?)
 ON CONFLICT(day,room_id,device_id) DO UPDATE SET kwh=kwh+excluded.kwh,watts=excluded.watts,volts=excluded.volts,amps=excluded.amps,updated_at=excluded.updated_at`, *d.RoomID, d.ID, day, delta, w, v, a, ts(now))
		if err != nil {
			return err
		}
		return logEnergy(tx, now, day, *d.RoomID, d.ID)
	})
}

func logEnergy(tx *sql.Tx, now time.Time, day string, room, device int64) error {
	var id int64
	if err := tx.QueryRow("SELECT id FROM room_energy WHERE day=? AND room_id=? AND device_id=?", day, room, device).Scan(&id); err != nil {
		return err
	}
	return logChange(tx, now, "room_energy", id)
}

type RoomEnergy struct {
	Room  string   `json:"room"`
	KWh   *float64 `json:"kwh"`
	Watts *float64 `json:"watts"`
	Volts *float64 `json:"volts"`
	Amps  *float64 `json:"amps"`
	Last  string   `json:"last"`
}

func (h *Hotel) Energy(ctx context.Context, day string) ([]RoomEnergy, error) {
	if day == "" {
		day = h.Today()
	}
	if _, err := time.Parse(dateLayout, day); err != nil {
		return nil, invalid("choose a day")
	}
	rows, err := h.db.QueryContext(ctx, `SELECT r.number,CASE WHEN COUNT(e.watts)>0 OR SUM(e.kwh)>0 THEN SUM(e.kwh) END,SUM(e.watts),AVG(e.volts),SUM(e.amps),MAX(e.updated_at)
 FROM room_energy e JOIN rooms r ON r.id=e.room_id WHERE e.day=? GROUP BY e.room_id ORDER BY r.number LIMIT 2000`, day)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RoomEnergy{}
	for rows.Next() {
		var line RoomEnergy
		if err := rows.Scan(&line.Room, &line.KWh, &line.Watts, &line.Volts, &line.Amps, &line.Last); err != nil {
			return nil, err
		}
		out = append(out, line)
	}
	return out, rows.Err()
}
