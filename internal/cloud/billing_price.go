package cloud

import (
	"context"
	"database/sql"
	"fmt"
)

// What a hotel pays for its rooms (T185).
//
// Everything is set in the admin console and may be left out:
//   - a price per room, and a lower one for each room after the first N;
//   - the least a hotel pays each month;
//   - a year at once for the price of fewer months;
//   - a price agreed with one hotel alone;
//   - counting the most rooms switched on at once in the last 31 days, so a
//     hotel can't switch rooms off just before its bill is made.
//
// A bill keeps the prices and the rooms it was made with (rule 8).

// roomDays is how far back the highest number of rooms is looked for.
const roomDays = 31

// roomPlan is the price one hotel pays on one day.
type roomPlan struct {
	Price, Minimum int64
	ExtraAfter     int // rooms after this many cost ExtraPrice each; 0: never
	ExtraPrice     int64
	YearMonths     int  // a year costs this many months; 0: not offered
	Own            bool // agreed with this hotel alone
}

// planFor is the plan of a hotel on day: its own price if it has one, or
// everybody's.
func planFor(set BillingSettings, sub Subscription, day string) roomPlan {
	p := roomPlan{Price: set.PricePerRoomKobo, Minimum: set.MinimumKobo, ExtraAfter: set.ExtraAfter, ExtraPrice: set.ExtraRoomKobo, YearMonths: set.YearMonths}
	if sub.OwnPrice.Valid && (sub.OwnUntil == "" || day <= sub.OwnUntil) {
		p.Price, p.ExtraAfter, p.ExtraPrice, p.Own = sub.OwnPrice.Int64, 0, 0, true
		if sub.OwnMinimum.Valid {
			p.Minimum = sub.OwnMinimum.Int64
		}
	}
	return p
}

// extra is how many of the rooms get the lower price.
func (p roomPlan) extra(rooms int) int {
	if p.ExtraAfter <= 0 {
		return 0
	}
	return max(0, rooms-p.ExtraAfter)
}

// month is what these rooms cost for a month, never below the minimum.
func (p roomPlan) month(rooms int) int64 {
	x := p.extra(rooms)
	return max(int64(rooms-x)*p.Price+int64(x)*p.ExtraPrice, p.Minimum)
}

// year is the price of twelve months paid at once, or 0 if not offered.
func (p roomPlan) year(rooms int) int64 { return p.month(rooms) * int64(p.YearMonths) }

// bill is the bill for the period starting at start.
func (p roomPlan) bill(tenantID int64, start string, anchor, rooms int, roomsDay string) Invoice {
	inv := Invoice{TenantID: tenantID, PeriodStart: start, PeriodEnd: addMonth(start, anchor), Months: 1,
		Rooms: rooms, PricePerRoomKobo: p.Price, AmountKobo: p.month(rooms), YearKobo: p.year(rooms), RoomsDay: roomsDay}
	if inv.ExtraRooms = p.extra(rooms); inv.ExtraRooms > 0 {
		inv.ExtraRoomKobo = p.ExtraPrice
	}
	return inv
}

// How says how a bill's monthly amount came about: "50 rooms x ₦1,500 +
// 10 rooms x ₦1,000".
func (i Invoice) How() string {
	sum := int64(i.Rooms-i.ExtraRooms)*i.PricePerRoomKobo + int64(i.ExtraRooms)*i.ExtraRoomKobo
	if i.Months > 1 {
		return fmt.Sprintf("%d months, %d room(s)", i.Months, i.Rooms)
	}
	if i.AmountKobo > sum {
		return "monthly minimum"
	}
	how := fmt.Sprintf("%d room(s) x %s", i.Rooms-i.ExtraRooms, Naira(i.PricePerRoomKobo))
	if i.ExtraRooms > 0 {
		how += fmt.Sprintf(" + %d x %s", i.ExtraRooms, Naira(i.ExtraRoomKobo))
	}
	return how
}

// choose is the bill as it will be if paid for this many months: 12 when
// a year was offered on it, otherwise one month.
func (i Invoice) choose(months, anchor int) Invoice {
	if months == 12 && i.YearKobo > 0 && i.Months <= 1 {
		i.AmountKobo, i.Months, i.PeriodEnd = i.YearKobo, 12, addMonths(i.PeriodStart, anchor, 12)
	}
	return i
}

// freeMonths is what paying for a year saves, in whole months.
func (i Invoice) freeMonths() int64 {
	if i.YearKobo <= 0 || i.AmountKobo <= 0 || i.Months > 1 {
		return 0
	}
	return 12 - i.YearKobo/i.AmountKobo
}

// ---- how many rooms ----

// noteRooms keeps the most rooms each hotel had switched on today. The
// hotels' files are read only where they changed since the last look.
func (s *Server) noteRooms(ctx context.Context, today string) error {
	s.lookAtFigures(ctx, true)
	return s.control.KeepRoomCounts(ctx, today)
}

// KeepRoomCounts copies today's figures, keeping the higher one, and drops
// days no bill can look at any more.
func (c *Control) KeepRoomCounts(ctx context.Context, today string) error {
	if _, err := c.db.ExecContext(ctx, `INSERT INTO room_counts(tenant_id,day,rooms)
		SELECT f.tenant_id,?,f.rooms FROM hotel_figures f JOIN tenants t ON t.id=f.tenant_id WHERE f.err=''
		ON CONFLICT(tenant_id,day) DO UPDATE SET rooms=excluded.rooms WHERE excluded.rooms>room_counts.rooms`, today); err != nil {
		return err
	}
	_, err := c.db.ExecContext(ctx, `DELETE FROM room_counts WHERE day<?`, addDays(today, -400))
	return err
}

// HighestRooms is the most rooms seen since from, and the last day it was seen.
func (c *Control) HighestRooms(ctx context.Context, tenantID int64, from string) (int, string, error) {
	var n int
	var day string
	err := c.db.QueryRowContext(ctx, `SELECT rooms,day FROM room_counts WHERE tenant_id=? AND day>=? ORDER BY rooms DESC,day DESC LIMIT 1`, tenantID, from).Scan(&n, &day)
	if err == sql.ErrNoRows {
		return 0, "", nil
	}
	return n, day, err
}

// roomsToBill is how many rooms a bill made today is for. day is set when
// that number is from an earlier day than today.
func (s *Server) roomsToBill(ctx context.Context, tenantID int64, set BillingSettings, today string) (rooms, now int, day string, err error) {
	st := s.readHotelStats(ctx, tenantID, "", "")
	if st.Err != "" {
		return 0, 0, "", fmt.Errorf("counting rooms: %s", st.Err)
	}
	if !set.CountHighest {
		return st.Rooms, st.Rooms, "", nil
	}
	high, on, err := s.control.HighestRooms(ctx, tenantID, addDays(today, 1-roomDays))
	if err != nil {
		return 0, 0, "", err
	}
	if high > st.Rooms {
		return high, st.Rooms, on, nil
	}
	return st.Rooms, st.Rooms, "", nil
}

// ---- trying a price before saving it ----

type pricePreview struct {
	Hotels    int   `json:"hotels"`     // that will pay one day: not free for good, and with rooms
	NoRooms   int   `json:"no_rooms"`   // no rooms yet: left out of the money
	FreeEver  int   `json:"free"`       // free with no end date
	Rooms     int   `json:"rooms"`      // in those hotels
	NowKobo   int64 `json:"now_kobo"`   // a month at today's prices, once every free time is over
	NewKobo   int64 `json:"new_kobo"`   // a month at the prices tried
	AtMinimum int   `json:"at_minimum"` // hotels that would pay the least there is
	More      int   `json:"more"`       // hotels that would pay more than now
	Less      int   `json:"less"`
	Examples  []struct {
		Rooms int   `json:"rooms"`
		Month int64 `json:"month_kobo"`
		Year  int64 `json:"year_kobo"`
	} `json:"examples"`
}

// previewPrices works out what every hotel would pay with other prices.
// Nothing is saved.
func (s *Server) previewPrices(ctx context.Context, set BillingSettings) (pricePreview, error) {
	var p pricePreview
	if err := set.check(); err != nil {
		return p, err
	}
	now, err := s.control.BillingSettings(ctx)
	if err != nil {
		return p, err
	}
	subs, err := s.control.Subscriptions(ctx)
	if err != nil {
		return p, err
	}
	s.lookAtFigures(ctx, false)
	rows, err := s.control.db.QueryContext(ctx, `SELECT t.id,coalesce(f.rooms,0) FROM tenants t LEFT JOIN hotel_figures f ON f.tenant_id=t.id`)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	today := lagosDate(s.now())
	for rows.Next() {
		var id int64
		var rooms int
		if err := rows.Scan(&id, &rooms); err != nil {
			return p, err
		}
		sub := subs[id]
		switch {
		case sub.Free:
			p.FreeEver++
			continue
		case rooms == 0:
			p.NoRooms++
			continue
		}
		plan := planFor(set, sub, today)
		was, will := planFor(now, sub, today).month(rooms), plan.month(rooms)
		p.Hotels++
		p.Rooms += rooms
		p.NowKobo += was
		p.NewKobo += will
		if plan.Minimum > 0 && will == plan.Minimum {
			p.AtMinimum++
		}
		if will > was {
			p.More++
		} else if will < was {
			p.Less++
		}
	}
	all := planFor(set, Subscription{}, today)
	for _, n := range []int{5, 10, 30, 60, 100} {
		p.Examples = append(p.Examples, struct {
			Rooms int   `json:"rooms"`
			Month int64 `json:"month_kobo"`
			Year  int64 `json:"year_kobo"`
		}{n, all.month(n), all.year(n)})
	}
	return p, rows.Err()
}

// plural is "1 month" or "3 months".
func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}
