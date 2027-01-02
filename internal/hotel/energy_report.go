package hotel

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"time"
)

// Electricity over a day, a week or a month (#272). Everything here is an
// estimate from the switches' own meters: it is never put on a guest's bill.

const energyMostDays = 92

// EnergyLine is one room, kind of device or day.
type EnergyLine struct {
	Name string  `json:"name"`
	KWh  float64 `json:"kwh"`
	// EmptyKWh was used on days nobody stayed in the room.
	EmptyKWh float64 `json:"empty_kwh"`
	CostKobo int64   `json:"cost_kobo"`
	Days     int     `json:"days,omitempty"` // days with a reading
}

// EnergyReport is what the rooms used from one day to another, both included.
type EnergyReport struct {
	From      string       `json:"from"`
	To        string       `json:"to"`
	PriceKobo int64        `json:"price_kobo"` // 0: not given, so no costs
	Total     EnergyLine   `json:"total"`
	Rooms     []EnergyLine `json:"rooms"`
	Kinds     []EnergyLine `json:"kinds"`
	Days      []EnergyLine `json:"days"`
	// NoReading are rooms with a switch and nothing measured in that time:
	// their use isn't known, which isn't the same as none.
	NoReading []string `json:"no_reading"`
}

// costKobo is what so much electricity costs, rounded half up. It counts in
// whole watt-hours, so no money is worked out in fractions.
func costKobo(kwh float64, price int64) int64 {
	return (int64(math.Round(kwh*1000))*price + 500) / 1000
}

func (h *Hotel) EnergyReport(ctx context.Context, from, to string) (EnergyReport, error) {
	if to == "" {
		to = h.Today()
	}
	if from == "" {
		from = to
	}
	r := EnergyReport{From: from, To: to, Rooms: []EnergyLine{}, Kinds: []EnergyLine{}, Days: []EnergyLine{}, NoReading: []string{}}
	if !validDate(from) || !validDate(to) || from > to {
		return r, invalid("choose a first and a last day")
	}
	if addDays(from, energyMostDays) <= to {
		return r, invalid("choose at most %d days", energyMostDays)
	}
	s, err := h.PowerSettings(ctx)
	if err != nil {
		return r, err
	}
	r.PriceKobo = *s.PriceKobo
	// A stay counts on its first and last day too, so a room is called empty
	// only on days nobody was there at all.
	rows, err := h.db.QueryContext(ctx, `SELECT r.number, p.kind, e.day, e.kwh, e.watts IS NOT NULL OR e.kwh > 0,
			NOT EXISTS (SELECT 1 FROM bookings b WHERE b.room_id = e.room_id AND b.status IN ('checked_in', 'checked_out') AND b.check_in <= e.day AND
				(b.check_out >= e.day OR b.status = 'checked_in'))
		FROM room_energy e JOIN rooms r ON r.id = e.room_id JOIN power_devices p ON p.id = e.device_id
		WHERE e.day BETWEEN ? AND ? ORDER BY e.day`, from, to)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	rooms, kinds, days := map[string]*EnergyLine{}, map[string]*EnergyLine{}, map[string]*EnergyLine{}
	seen := map[string]bool{}
	add := func(m map[string]*EnergyLine, name string, kwh float64, empty bool) *EnergyLine {
		l := m[name]
		if l == nil {
			l = &EnergyLine{Name: name}
			m[name] = l
		}
		l.KWh += kwh
		if empty {
			l.EmptyKWh += kwh
		}
		return l
	}
	total := map[string]*EnergyLine{}
	for rows.Next() {
		var room, kind, day string
		var kwh float64
		var known, empty bool
		if err := rows.Scan(&room, &kind, &day, &kwh, &known, &empty); err != nil {
			return r, err
		}
		if !known {
			continue
		}
		l := add(rooms, room, kwh, empty)
		if !seen[room+"|"+day] {
			seen[room+"|"+day] = true
			l.Days++
		}
		add(kinds, kind, kwh, empty)
		add(days, day, kwh, empty)
		add(total, "", kwh, empty)
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	list := func(m map[string]*EnergyLine, less func(a, b EnergyLine) bool) []EnergyLine {
		out := make([]EnergyLine, 0, len(m))
		for _, l := range m {
			l.CostKobo = costKobo(l.KWh, r.PriceKobo)
			out = append(out, *l)
		}
		sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
		return out
	}
	most := func(a, b EnergyLine) bool { return a.KWh > b.KWh || a.KWh == b.KWh && a.Name < b.Name }
	r.Rooms, r.Kinds = list(rooms, most), list(kinds, most)
	r.Days = list(days, func(a, b EnergyLine) bool { return a.Name < b.Name })
	if t := list(total, most); len(t) == 1 {
		r.Total = t[0]
	}
	r.NoReading, err = h.roomsWithoutReading(ctx, rooms)
	return r, err
}

func (h *Hotel) roomsWithoutReading(ctx context.Context, have map[string]*EnergyLine) ([]string, error) {
	out := []string{}
	rows, err := h.db.QueryContext(ctx, `SELECT DISTINCT r.number FROM power_devices p JOIN rooms r ON r.id = p.room_id ORDER BY r.number`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var n sql.NullString
		if err := rows.Scan(&n); err != nil {
			return out, err
		}
		if have[n.String] == nil {
			out = append(out, n.String)
		}
	}
	return out, rows.Err()
}

func validDate(s string) bool {
	t, err := time.Parse(dateLayout, s)
	return err == nil && t.Format(dateLayout) == s
}
