package hotel

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Season changes prices for a period.
type Season struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	StartDate  string `json:"start_date"`
	EndDate    string `json:"end_date"`
	RoomTypeID *int64 `json:"room_type_id"` // nil = all room types
	RateKobo   int64  `json:"rate_kobo"`    // fixed nightly rate, or 0
	AdjustPct  int    `json:"adjust_pct"`   // used when RateKobo is 0
	Active     bool   `json:"active"`
}

// Tax is a percentage added to bills, for stays checking in from
// EffectiveFrom (and before EffectiveTo, once it has been stopped).
type Tax struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	RateBP    int    `json:"rate_bp"`    // basis points: 750 = 7.5%
	AppliesTo string `json:"applies_to"` // rooms | all
	// InBarPrices: bar and restaurant prices already include this tax, so
	// it is not added again on bar items charged to a guest's bill.
	InBarPrices   bool   `json:"in_bar_prices"`
	Active        bool   `json:"active"`
	EffectiveFrom string `json:"effective_from"`
	EffectiveTo   string `json:"effective_to"`
}

// TaxLine is a tax worked out on a bill.
type TaxLine struct {
	Name       string `json:"name"`
	RateBP     int    `json:"rate_bp"`
	BaseKobo   int64  `json:"base_kobo,omitempty"` // what it was charged on
	AmountKobo int64  `json:"amount_kobo"`
	// BarIncluded: the bill has bar items, left out of the base because
	// their prices already include this tax.
	BarIncluded bool `json:"bar_included,omitempty"`
}

// NightPrice is the price of one night and why.
type NightPrice struct {
	Date     string `json:"date"`
	RateKobo int64  `json:"rate_kobo"`
	Why      string `json:"why"` // standard | weekend | season name
}

type queryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// priceStay prices each night of a stay for a room type.
// Order: a season for this room type, else a season for all types, else the
// weekend rate on Friday and Saturday nights, else the normal rate.
func priceStay(q queryer, typeID int64, in, out string) ([]NightPrice, int64, error) {
	var base, weekend int64
	if err := q.QueryRow(`SELECT rate_kobo, weekend_rate_kobo FROM room_types WHERE id = ?`, typeID).Scan(&base, &weekend); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, 0, invalid("unknown room type")
		}
		return nil, 0, err
	}
	rows, err := q.Query(`SELECT id, name, start_date, end_date, room_type_id, rate_kobo, adjust_pct FROM seasons
		WHERE active = 1 AND start_date < ? AND end_date >= ? AND (room_type_id IS NULL OR room_type_id = ?)
		ORDER BY room_type_id IS NULL, id DESC`, out, in, typeID)
	if err != nil {
		return nil, 0, err
	}
	var seasons []Season
	for rows.Next() {
		var s Season
		var rt sql.NullInt64
		if err := rows.Scan(&s.ID, &s.Name, &s.StartDate, &s.EndDate, &rt, &s.RateKobo, &s.AdjustPct); err != nil {
			rows.Close()
			return nil, 0, err
		}
		seasons = append(seasons, s)
	}
	rows.Close()

	start, _ := time.Parse(dateLayout, in)
	end, _ := time.Parse(dateLayout, out)
	var nights []NightPrice
	var total int64
	for d := start; d.Before(end); d = d.AddDate(0, 0, 1) {
		day := d.Format(dateLayout)
		n := NightPrice{Date: day, RateKobo: base, Why: "standard"}
		if wd := d.Weekday(); weekend > 0 && (wd == time.Friday || wd == time.Saturday) {
			n.RateKobo, n.Why = weekend, "weekend"
		}
		for _, s := range seasons { // most specific first
			if s.StartDate <= day && day <= s.EndDate {
				if s.RateKobo > 0 {
					n.RateKobo = s.RateKobo
				} else {
					// Round to the nearest naira.
					n.RateKobo = (n.RateKobo*int64(100+s.AdjustPct) + 5000) / 10000 * 100
				}
				n.Why = s.Name
				break
			}
		}
		nights = append(nights, n)
		total += n.RateKobo
	}
	return nights, total, nil
}

type taxRule struct {
	TaxLine
	applies  string
	inBar    bool
	from, to string
}

// loadTaxRules reads every tax once, for pricing many bills.
func loadTaxRules(q queryer) ([]taxRule, error) {
	rows, err := q.Query(`SELECT name, rate_bp, applies_to, in_bar_prices, effective_from, effective_to FROM taxes ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []taxRule
	for rows.Next() {
		var t taxRule
		if err := rows.Scan(&t.Name, &t.RateBP, &t.applies, &t.inBar, &t.from, &t.to); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// computeTaxes works out the taxes on a bill for a stay checking in on
// checkIn. Taxes for "rooms" use the room charge; taxes for "all" use
// room + extras - discounts, leaving out bar and restaurant items (barKobo,
// part of chargesKobo) for a tax their prices already include.
func computeTaxes(q queryer, checkIn string, roomKobo, chargesKobo, barKobo, discountsKobo int64) ([]TaxLine, int64, error) {
	rules, err := loadTaxRules(q)
	if err != nil {
		return nil, 0, err
	}
	lines, total := taxLines(rules, checkIn, roomKobo, chargesKobo, barKobo, discountsKobo)
	return lines, total, nil
}

func taxLines(rules []taxRule, checkIn string, roomKobo, chargesKobo, barKobo, discountsKobo int64) ([]TaxLine, int64) {
	lines := []TaxLine{}
	var total int64
	for _, r := range rules {
		if r.from > checkIn || r.to != "" && checkIn >= r.to {
			continue
		}
		t := r.TaxLine
		base := roomKobo
		if r.applies == "all" {
			extras := chargesKobo
			if r.inBar && barKobo > 0 {
				extras -= barKobo
				t.BarIncluded = true
			}
			base = max(roomKobo+extras-discountsKobo, 0)
		}
		t.BaseKobo = base
		t.AmountKobo = (base*int64(t.RateBP) + 5000) / 10000
		if t.AmountKobo == 0 {
			continue
		}
		total += t.AmountKobo
		lines = append(lines, t)
	}
	return lines, total
}

// Quote prices a stay (room type or a specific room) including taxes.
type Quote struct {
	Nights    []NightPrice `json:"nights"`
	RoomKobo  int64        `json:"room_kobo"`
	Taxes     []TaxLine    `json:"taxes"`
	TaxKobo   int64        `json:"tax_kobo"`
	GrandKobo int64        `json:"grand_kobo"`
}

// QuoteStay prices a stay for a room type.
func (h *Hotel) QuoteStay(ctx context.Context, typeID int64, in, out string) (Quote, error) {
	if _, err := h.stay(in, out, false); err != nil {
		return Quote{}, err
	}
	var q Quote
	var err error
	if q.Nights, q.RoomKobo, err = priceStay(h.db, typeID, in, out); err != nil {
		return q, err
	}
	if q.Taxes, q.TaxKobo, err = computeTaxes(h.db, in, q.RoomKobo, 0, 0, 0); err != nil {
		return q, err
	}
	q.GrandKobo = q.RoomKobo + q.TaxKobo
	return q, nil
}

// fillTax adds the taxes due on the room charge to a single booking.
func (h *Hotel) fillTax(b *Booking) {
	if b.ID == 0 {
		return
	}
	room := roomCharge(b.Status, b.TotalKobo, b.CancelFeeKobo)
	_, tax, err := computeTaxes(h.db, b.CheckIn, taxedRoom(b.Status, room), 0, 0, 0)
	if err == nil {
		b.TaxKobo = tax
		b.GrandTotalKobo = room + tax
	}
}

// ---- seasons and taxes setup ----

func (h *Hotel) SaveSeason(ctx context.Context, s Season) (Season, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return s, invalid("season name is required")
	}
	if _, err := h.stay(s.StartDate, mustNext(s.EndDate), false); err != nil || s.EndDate < s.StartDate {
		return s, invalid("season dates are not valid")
	}
	if s.RateKobo < 0 || s.AdjustPct < -90 || s.AdjustPct > 500 {
		return s, invalid("rate cannot be negative and the change must be between -90%% and +500%%")
	}
	if s.RoomTypeID != nil && *s.RoomTypeID == 0 {
		s.RoomTypeID = nil
	}
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if s.ID == 0 {
			res, err := tx.Exec(`INSERT INTO seasons (name, start_date, end_date, room_type_id, rate_kobo, adjust_pct, active, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, s.Name, s.StartDate, s.EndDate, nullable(s.RoomTypeID), s.RateKobo, s.AdjustPct, s.Active, ts(now))
			if err != nil {
				return err
			}
			s.ID, _ = res.LastInsertId()
		} else if res, err := tx.Exec(`UPDATE seasons SET name = ?, start_date = ?, end_date = ?, room_type_id = ?, rate_kobo = ?,
			adjust_pct = ?, active = ?, updated_at = ? WHERE id = ?`, s.Name, s.StartDate, s.EndDate, nullable(s.RoomTypeID),
			s.RateKobo, s.AdjustPct, s.Active, ts(now), s.ID); err != nil {
			return err
		} else if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return logChange(tx, now, "seasons", s.ID)
	})
	return s, err
}

func mustNext(d string) string {
	t, err := time.Parse(dateLayout, d)
	if err != nil {
		return d
	}
	return t.AddDate(0, 0, 1).Format(dateLayout)
}

func (h *Hotel) ListSeasons(ctx context.Context) ([]Season, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, name, start_date, end_date, room_type_id, rate_kobo, adjust_pct, active
		FROM seasons ORDER BY start_date DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Season{}
	for rows.Next() {
		var s Season
		var rt sql.NullInt64
		if err := rows.Scan(&s.ID, &s.Name, &s.StartDate, &s.EndDate, &rt, &s.RateKobo, &s.AdjustPct, &s.Active); err != nil {
			return nil, err
		}
		if rt.Valid {
			s.RoomTypeID = &rt.Int64
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (h *Hotel) SaveTax(ctx context.Context, t Tax) (Tax, error) {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" {
		return t, invalid("tax name is required")
	}
	if t.RateBP < 0 || t.RateBP > 10000 {
		return t, invalid("rate must be between 0%% and 100%%")
	}
	if t.AppliesTo != "rooms" && t.AppliesTo != "all" {
		return t, invalid("applies_to must be rooms or all")
	}
	if t.InBarPrices && t.AppliesTo != "all" {
		return t, invalid("only a tax charged on room + extras can be included in bar and restaurant prices")
	}
	today := h.Today()
	if t.EffectiveFrom == "" {
		t.EffectiveFrom = today
	}
	if _, err := time.Parse(dateLayout, t.EffectiveFrom); err != nil {
		return t, invalid("start date must be a date like 2026-01-31")
	}
	// Bills never change after the fact (rule 8): a guest's taxes are those
	// in force on their check-in day, so adding, changing, stopping or
	// restarting a tax must not reach a day on which guests have already
	// arrived. Such a change starts tomorrow at the earliest (as a new
	// version of the tax when it changes one in use); a tax nobody has
	// stayed under yet is simply corrected.
	tomorrow := mustDate(today).AddDate(0, 0, 1).Format(dateLayout)
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		// arrived: has anyone checked in, or been due, from `from` up to
		// today (and before `before`, if set)?
		arrived := func(from, before string) (bool, error) {
			if from > today {
				return false, nil
			}
			var yes bool
			err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM bookings WHERE check_in >= ? AND check_in <= ?
				AND (? = '' OR check_in < ?))`, from, today, before, before).Scan(&yes)
			return yes, err
		}
		if t.ID == 0 {
			yes, err := arrived(t.EffectiveFrom, "")
			if err != nil {
				return err
			}
			if yes {
				t.EffectiveFrom = tomorrow
			}
			if !t.Active {
				t.EffectiveTo = t.EffectiveFrom
			}
			return h.insertTax(tx, now, &t)
		}
		var old Tax
		if err := tx.QueryRow(`SELECT name, rate_bp, applies_to, in_bar_prices, effective_from, effective_to FROM taxes WHERE id = ?`,
			t.ID).Scan(&old.Name, &old.RateBP, &old.AppliesTo, &old.InBarPrices, &old.EffectiveFrom, &old.EffectiveTo); err != nil {
			return ErrNotFound
		}
		if old.EffectiveTo != "" {
			var newer int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM taxes WHERE id != ? AND name = ? AND effective_from >= ?`,
				t.ID, old.Name, old.EffectiveTo).Scan(&newer); err != nil {
				return err
			}
			if newer > 0 {
				return invalid("this is an older version of %s: edit the current one instead", old.Name)
			}
		}
		version := false
		var err error
		if t.RateBP != old.RateBP || t.AppliesTo != old.AppliesTo || t.InBarPrices != old.InBarPrices {
			// Guests who arrived under it keep the old rate, base or bar setting.
			if version, err = arrived(old.EffectiveFrom, old.EffectiveTo); err != nil {
				return err
			}
		}
		if !version && t.Active && old.EffectiveTo != "" && old.EffectiveTo <= today {
			// Turning a stopped tax back on must not add it to guests who
			// arrived while it was off.
			if version, err = arrived(old.EffectiveTo, ""); err != nil {
				return err
			}
		}
		if version {
			from := max(t.EffectiveFrom, tomorrow)
			end := from
			if old.EffectiveTo != "" && old.EffectiveTo < end {
				end = old.EffectiveTo
			}
			if _, err := tx.Exec(`UPDATE taxes SET effective_to = ?, updated_at = ? WHERE id = ?`, end, ts(now), t.ID); err != nil {
				return err
			}
			if err := logChange(tx, now, "taxes", t.ID); err != nil {
				return err
			}
			t.ID, t.EffectiveFrom, t.EffectiveTo = 0, from, ""
			if !t.Active {
				t.EffectiveTo = from
			}
			return h.insertTax(tx, now, &t)
		}
		switch {
		case !t.Active && old.EffectiveTo == "":
			// Stopping ends it today, or tomorrow if guests already
			// arrived today with it on their bill.
			t.EffectiveTo = today
			if old.EffectiveFrom <= today {
				yes, err := arrived(today, "")
				if err != nil {
					return err
				}
				if yes {
					t.EffectiveTo = tomorrow
				}
			}
		case !t.Active:
			t.EffectiveTo = old.EffectiveTo
		default: // still on, or back on with nobody arrived while it was off
			t.EffectiveTo = ""
		}
		if _, err := tx.Exec(`UPDATE taxes SET name = ?, rate_bp = ?, applies_to = ?, in_bar_prices = ?, active = ?, effective_from = ?,
			effective_to = ?, updated_at = ? WHERE id = ?`, t.Name, t.RateBP, t.AppliesTo, t.InBarPrices, t.Active, t.EffectiveFrom,
			t.EffectiveTo, ts(now), t.ID); err != nil {
			return err
		}
		return logChange(tx, now, "taxes", t.ID)
	})
	return t, err
}

func (h *Hotel) insertTax(tx *sql.Tx, now time.Time, t *Tax) error {
	res, err := tx.Exec(`INSERT INTO taxes (name, rate_bp, applies_to, in_bar_prices, active, effective_from, effective_to, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, t.Name, t.RateBP, t.AppliesTo, t.InBarPrices, t.Active, t.EffectiveFrom, t.EffectiveTo, ts(now))
	if err != nil {
		return err
	}
	t.ID, _ = res.LastInsertId()
	return logChange(tx, now, "taxes", t.ID)
}

func (h *Hotel) ListTaxes(ctx context.Context) ([]Tax, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT id, name, rate_bp, applies_to, in_bar_prices, active, effective_from, effective_to FROM taxes ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tax{}
	for rows.Next() {
		var t Tax
		if err := rows.Scan(&t.ID, &t.Name, &t.RateBP, &t.AppliesTo, &t.InBarPrices, &t.Active, &t.EffectiveFrom, &t.EffectiveTo); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
