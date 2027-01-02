package hotel

// Which rooms can be sold online on which nights, small enough to keep in
// memory for every hotel (T162). Search asks it which hotels have a room for
// a guest's dates without opening any hotel's database.
//
// It only ever helps a guest choose. A booking is checked again, inside the
// step that makes it, by the hotel's own system (rule 3): nothing here may be
// used to accept one.

import (
	"context"
	"time"
)

// OpenNights is a hotel's rooms for sale online and when each is taken.
type OpenNights struct {
	types     []openType
	taxes     []taxRule
	checkInAt string // for the cancellation rule
	freeHours int
	// Due is when the answer changes by itself: a hold runs out, or a guest
	// still in the room at check-out time keeps it another night. Zero: only
	// a change at the hotel changes it.
	Due time.Time
}

type openType struct {
	name          string
	capacity      int
	rate, weekend int64
	seasons       []openSeason // those that fit it, the one that counts first
	rooms         [][]nights   // when each room is taken
}

// openSeason is a Season's nights and what it does to the price.
type openSeason struct {
	from, to uint16 // both nights included
	rate     int64
	pct      int
}

// price is priceStay from memory.
func (t openType) price(in, out uint16) int64 {
	var total int64
	for d := in; d < out; d++ {
		rate := t.rate
		if wd := (int(d) + 3) % 7; t.weekend > 0 && (wd == 5 || wd == 6) { // dayZero was a Wednesday
			rate = t.weekend
		}
		for _, s := range t.seasons {
			if s.from <= d && d <= s.to {
				if s.rate > 0 {
					rate = s.rate
				} else {
					rate = (rate*int64(100+s.pct) + 5000) / 10000 * 100
				}
				break
			}
		}
		total += rate
	}
	return total
}

// tax is computeTaxes for the room charge of a stay from checkIn.
func (o OpenNights) tax(checkIn string, room int64) int64 {
	var total int64
	for _, r := range o.taxes {
		if r.from <= checkIn && (r.to == "" || checkIn < r.to) {
			total += (room*int64(r.RateBP) + 5000) / 10000
		}
	}
	return total
}

// FreeCancelUntil is when free cancellation ends for a stay from checkIn.
func (o OpenNights) FreeCancelUntil(checkIn string) time.Time {
	t, err := freeCancelUntil(checkIn, o.checkInAt, o.freeHours)
	if err != nil {
		return time.Time{}
	}
	return t
}

// nights is a stay as days since dayZero: from the first night up to, not
// including, the day of leaving. Four bytes for a booking.
type nights struct{ from, to uint16 }

var dayZero = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

func dayNumber(date string) (uint16, bool) {
	t, err := time.Parse(dateLayout, date)
	n := int(t.Sub(dayZero).Hours() / 24)
	if err != nil || n < 0 || n > 65000 {
		return 0, false
	}
	return uint16(n), true
}

func dayDate(n uint16) string { return dayZero.AddDate(0, 0, int(n)).Format(dateLayout) }

// OpenNights reads the summary. It counts a room as taken just as
// Availability does; TestOpenNightsAgreeWithAvailability compares the two.
func (h *Hotel) OpenNights(ctx context.Context) (OpenNights, error) {
	var out OpenNights
	now := h.now()
	cutoff, tomorrow, err := stillIn(h.db, ts(now), true)
	if err != nil {
		return out, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT rt.id, rt.name, rt.capacity, rt.rate_kobo, rt.weekend_rate_kobo, r.id FROM room_types rt JOIN rooms r ON r.room_type_id = rt.id
		WHERE rt.sell_online = 1 AND r.active = 1 AND r.hk_status != 'out_of_order' ORDER BY rt.rate_kobo, rt.id, r.id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	type place struct{ kind, room int }
	at, kinds, last := map[int64]place{}, map[int64]int{}, int64(0)
	for rows.Next() {
		var typeID, roomID int64
		var t openType
		if err := rows.Scan(&typeID, &t.name, &t.capacity, &t.rate, &t.weekend, &roomID); err != nil {
			return out, err
		}
		if len(out.types) == 0 || typeID != last {
			out.types, last = append(out.types, t), typeID
			kinds[typeID] = len(out.types) - 1
		}
		k := &out.types[len(out.types)-1]
		at[roomID] = place{len(out.types) - 1, len(k.rooms)}
		k.rooms = append(k.rooms, nil)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	rows.Close()

	if out.taxes, err = loadTaxRules(h.db); err != nil {
		return out, err
	}
	if err := h.db.QueryRowContext(ctx, `SELECT check_in_time, cancel_free_hours FROM hotel_profile WHERE id = 1`).Scan(&out.checkInAt, &out.freeHours); err != nil {
		return out, err
	}
	seasons, err := h.db.QueryContext(ctx, `SELECT start_date, end_date, coalesce(room_type_id, 0), rate_kobo, adjust_pct FROM seasons
		WHERE active = 1 AND end_date >= ? ORDER BY room_type_id IS NULL, id DESC`, h.Today())
	if err != nil {
		return out, err
	}
	defer seasons.Close()
	for seasons.Next() {
		var from, to string
		var typeID int64
		var s openSeason
		if err := seasons.Scan(&from, &to, &typeID, &s.rate, &s.pct); err != nil {
			return out, err
		}
		var okA, okB bool
		if s.from, okA = dayNumber(from); !okA {
			continue
		}
		if s.to, okB = dayNumber(to); !okB {
			continue
		}
		for id, i := range kinds {
			if typeID == 0 || typeID == id {
				out.types[i].seasons = append(out.types[i].seasons, s)
			}
		}
	}
	if err := seasons.Err(); err != nil {
		return out, err
	}
	seasons.Close()

	due := func(t time.Time) {
		if t.After(now) && (out.Due.IsZero() || t.Before(out.Due)) {
			out.Due = t
		}
	}
	inHouse := false
	taken, err := h.db.QueryContext(ctx, `SELECT room_id, check_in, check_out, status, coalesce(hold_expires_at, '') FROM stay_rooms b
		WHERE `+blocking+` AND (check_out > ? OR status = 'checked_in')
		UNION ALL SELECT room_id, check_in, check_out, 'block', '' FROM room_blocks WHERE check_out > ?`, ts(now), h.Today(), h.Today())
	if err != nil {
		return out, err
	}
	defer taken.Close()
	for taken.Next() {
		var roomID int64
		var in, to, status, until string
		if err := taken.Scan(&roomID, &in, &to, &status, &until); err != nil {
			return out, err
		}
		if status == "checked_in" {
			inHouse = true
			if to <= cutoff { // overstaying: theirs until tomorrow
				to = max(to, tomorrow)
			}
		}
		if t, err := time.Parse(time.RFC3339, until); status == "hold" && err == nil {
			due(t)
		}
		p, sold := at[roomID]
		a, okA := dayNumber(in)
		b, okB := dayNumber(to)
		if !sold || !okA || !okB || b <= a {
			continue
		}
		room := &out.types[p.kind].rooms[p.room]
		*room = append(*room, nights{a, b})
	}
	if err := taken.Err(); err != nil {
		return out, err
	}
	taken.Close()
	if inHouse { // stillIn moves on at midnight and at check-out time
		local := now.In(lagosLoc)
		midnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, lagosLoc)
		due(midnight)
		var checkout string
		if err := h.db.QueryRowContext(ctx, `SELECT coalesce(max(checkout_time), '') FROM hotel_profile WHERE id = 1`).Scan(&checkout); err != nil {
			return out, err
		}
		if t, err := time.Parse("15:04", checkout); err == nil {
			due(time.Date(local.Year(), local.Month(), local.Day(), t.Hour(), t.Minute()+1, 0, 0, lagosLoc))
		}
	}
	return out, nil
}

// What a hotel has for a stay.
const (
	StayFree  = "free"
	StayFull  = "full"  // it has such rooms, but not on those nights
	StaySmall = "small" // its rooms can't sleep the party on any night
)

// StayFit is the cheapest way a hotel can take a party on some nights.
type StayFit struct {
	State string `json:"state"`
	Rooms int    `json:"rooms,omitempty"` // may be more than asked for, if the party needs them
	// TotalKobo is what those rooms cost for the whole stay, taxes included:
	// the total the hotel's own page shows. RateKobo is the average night
	// before taxes.
	TotalKobo int64  `json:"total_kobo,omitempty"`
	RateKobo  int64  `json:"rate_kobo,omitempty"`
	Room      string `json:"room,omitempty"` // the kind of room, when it is one
	Left      int    `json:"left,omitempty"` // free rooms that could be one of them
	Next      string `json:"next,omitempty"` // full: when the same stay can start
	NextOut   string `json:"next_out,omitempty"`
}

// StayWanted is what a guest looks for.
type StayWanted struct {
	CheckIn, CheckOut       string
	Adults, Children, Rooms int
}

func (o OpenNights) Fit(w StayWanted) StayFit {
	in, okIn := dayNumber(w.CheckIn)
	out, okOut := dayNumber(w.CheckOut)
	if !okIn || !okOut || out <= in || w.Adults < 1 || w.Rooms < 1 {
		return StayFit{State: StaySmall}
	}
	var few [8]int // enough for nearly every hotel, without asking for memory
	free := few[:0]
	for i := range o.types {
		free = append(free, o.types[i].free(in, out))
	}
	var pay [8]int64
	price := pay[:0]
	for i, t := range o.types {
		p := int64(0)
		if free[i] > 0 {
			p = t.price(in, out)
			p += o.tax(w.CheckIn, p)
		}
		price = append(price, p)
	}
	if total, room, n := o.cheapest(w, free, price); n > 0 {
		left := 0
		for i, t := range o.types {
			if n > 1 || t.capacity >= w.Adults+w.Children {
				left += free[i]
			}
		}
		f := StayFit{State: StayFree, Rooms: n, TotalKobo: total, Left: left}
		if n == 1 {
			f.Room = o.types[room].name
		}
		// Taxes are a share of the price, so the night before taxes follows
		// from the total; one room, nearly always, is worked out exactly.
		night := int64(out - in)
		if n == 1 {
			f.RateKobo = o.types[room].price(in, out) / night
		} else {
			bp := int64(10000)
			for _, r := range o.taxes {
				if r.from <= w.CheckIn && (r.to == "" || w.CheckIn < r.to) {
					bp += int64(r.RateBP)
				}
			}
			f.RateKobo = (total*10000/bp/night + 50) / 100 * 100
		}
		return f
	}
	for i := range o.types {
		free[i] = len(o.types[i].rooms)
	}
	if _, _, n := o.cheapest(w, free, price); n > 0 {
		return StayFit{State: StayFull}
	}
	return StayFit{State: StaySmall}
}

// Next is the first later day, within 60, the same stay can start.
func (o OpenNights) Next(w StayWanted) (in, out string) {
	a, okA := dayNumber(w.CheckIn)
	b, okB := dayNumber(w.CheckOut)
	if !okA || !okB || b <= a {
		return "", ""
	}
	for d := uint16(1); d <= 60; d++ {
		w.CheckIn, w.CheckOut = dayDate(a+d), dayDate(b+d)
		if o.Fit(w).State == StayFree {
			return w.CheckIn, w.CheckOut
		}
	}
	return "", ""
}

// Before is the closest earlier day, within 14 and not before today, the same
// stay can start.
func (o OpenNights) Before(w StayWanted, today string) (in, out string) {
	a, okA := dayNumber(w.CheckIn)
	b, okB := dayNumber(w.CheckOut)
	first, ok := dayNumber(today)
	if !okA || !okB || !ok || b <= a {
		return "", ""
	}
	for d := uint16(1); d <= 14 && d <= a && a-d >= first; d++ {
		w.CheckIn, w.CheckOut = dayDate(a-d), dayDate(b-d)
		if o.Fit(w).State == StayFree {
			return w.CheckIn, w.CheckOut
		}
	}
	return "", ""
}

func (t openType) free(in, out uint16) int {
	n := 0
	for _, taken := range t.rooms {
		ok := true
		for _, s := range taken {
			if s.from < out && in < s.to {
				ok = false
				break
			}
		}
		if ok {
			n++
		}
	}
	return n
}

// cheapest finds the least dear rooms that sleep the party, using as few more
// than asked for as it can, up to what can be booked online at once. Each room
// needs an adult. 0 rooms: there is no way. One room: also which kind.
func (o OpenNights) cheapest(w StayWanted, free []int, price []int64) (total int64, room, rooms int) {
	party := w.Adults + w.Children
	if w.Rooms == 1 { // nearly every search
		room = -1
		for i, t := range o.types {
			if free[i] > 0 && t.capacity >= party && (room < 0 || price[i] < price[room]) {
				room = i
			}
		}
		if room >= 0 {
			return price[room], room, 1
		}
	}
	most := min(MaxOnlineRooms, w.Adults)
	if w.Rooms > most || party > 40 {
		return 0, 0, 0
	}
	// best[n][c]: the least n rooms sleeping c (or more, at c = party) can cost.
	const none = int64(1) << 62
	var best [MaxOnlineRooms + 1][41]int64
	for n := range best {
		for c := range best[n] {
			best[n][c] = none
		}
	}
	best[0][0] = 0
	for i, t := range o.types {
		for range min(free[i], most) {
			for n := most; n > 0; n-- {
				for c := party; c >= 0; c-- {
					if best[n-1][c] == none {
						continue
					}
					to := min(party, c+t.capacity)
					best[n][to] = min(best[n][to], best[n-1][c]+price[i])
				}
			}
		}
	}
	for n := w.Rooms; n <= most; n++ {
		if best[n][party] < none {
			return best[n][party], 0, n
		}
	}
	return 0, 0, 0
}
