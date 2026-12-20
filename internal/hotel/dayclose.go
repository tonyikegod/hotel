package hotel

// End of day, also called the night audit (BACKLOG T17).
//
// Each hotel day is closed once it is over, one day at a time and in order.
// Closing a day:
//   - marks the unarrived guests the desk picks as no-shows;
//   - freezes the day's figures (the same Report the Reports page shows) in
//     day_closes, which is replicated, so the owner's morning summary uses
//     the figures the hotel signed off;
//   - records the guests still in after their departure date.
//
// Afterwards nothing can be dated on that day: bill lines and bar sales are
// always dated now, and dayOpen refuses them if the clock says otherwise.
// Mistakes found later are corrected on today's bill (a discount or refund).
//
// The hotel can switch on an automatic close at a time it sets. It never
// marks no-shows by itself: it lists the unarrived guests for the desk.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MaxAutoCatchUp is how many missed days one automatic run closes, at most.
const MaxAutoCatchUp = 62

// DayCloseItem is a booking listed when a day is closed.
type DayCloseItem struct {
	id       int64
	Ref      string `json:"ref"`
	Guest    string `json:"guest"`
	Phone    string `json:"phone,omitempty"`
	Room     string `json:"room"`
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
	Source   string `json:"source"`
	PaidKobo int64  `json:"paid_kobo"` // paid on the bill so far
	// Waiting: the guest came, and waited for the room (T102).
	Waiting bool `json:"waiting,omitempty"`
}

// DayClose is a closed day, as it was when it was closed.
type DayClose struct {
	ID         int64          `json:"id"`
	Date       string         `json:"date"`
	ClosedBy   string         `json:"closed_by"`
	Automatic  bool           `json:"automatic"`
	Totals     Summary        `json:"totals"`
	NoShows    []DayCloseItem `json:"no_shows"`
	NotArrived []DayCloseItem `json:"not_arrived"` // still expected; left open
	Overstays  []DayCloseItem `json:"overstays"`
	CreatedAt  string         `json:"created_at"`
}

// DayClosePreview is what the desk sees before closing the next day.
type DayClosePreview struct {
	Date       string         `json:"date"`        // the next day to close
	Ready      bool           `json:"ready"`       // that day is over and can be closed now
	LastClosed string         `json:"last_closed"` // "" if no day has been closed yet
	Behind     int            `json:"behind"`      // days that are over and not closed yet
	NotArrived []DayCloseItem `json:"not_arrived"`
	Overstays  []DayCloseItem `json:"overstays"`
	OpenOrders int            `json:"open_orders"` // bar and restaurant orders still open
	Totals     Summary        `json:"totals"`
}

// CloseDayRequest closes Date. NoShows are the unarrived bookings the desk
// confirmed as no-shows; the others stay open.
type CloseDayRequest struct {
	Date      string   `json:"date"`
	NoShows   []string `json:"no_shows"`
	By        Actor    `json:"-"`
	Automatic bool     `json:"-"`
	// NoShowUnpaid also marks as no-shows the guests who didn't arrive and
	// have paid nothing (the automatic close, when the hotel allows it).
	// Decided inside the close's transaction, so a payment taken a moment
	// before still counts.
	NoShowUnpaid bool `json:"-"`
}

// DayCloseSettings switch the automatic close on, at a time after midnight.
type DayCloseSettings struct {
	Auto bool   `json:"auto"`
	Time string `json:"time"` // HH:MM hotel time, from 00:00 to 11:59
	// NoShowUnpaid: the automatic close marks guests who didn't arrive and
	// paid nothing as no-shows, freeing their rooms (on by default; the
	// owner's decision, docs/decisions.md). Guests who paid anything, a
	// deposit or online, stay "not arrived" for the desk to decide.
	NoShowUnpaid bool `json:"no_show_unpaid"`
}

func addDays(date string, n int) string {
	d, err := time.Parse(dateLayout, date)
	if err != nil {
		return date
	}
	return d.AddDate(0, 0, n).Format(dateLayout)
}

func daysBetween(from, to string) int {
	a, err1 := time.Parse(dateLayout, from)
	b, err2 := time.Parse(dateLayout, to)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

// nextToClose is the day after the last closed one, or yesterday when no
// day has been closed yet.
func nextToClose(ctx context.Context, q reader, today string) (next, last string, err error) {
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(date), '') FROM day_closes`).Scan(&last); err != nil {
		return "", "", err
	}
	if last == "" {
		return addDays(today, -1), "", nil
	}
	return addDays(last, 1), last, nil
}

// dayOpen refuses a bill line or sale dated on a closed day. Lines are dated
// now and only past days can be closed, so this trips only when the
// computer's clock has gone back.
func (h *Hotel) dayOpen(tx *sql.Tx, now time.Time) error {
	var last string
	if err := tx.QueryRow(`SELECT COALESCE(MAX(date), '') FROM day_closes`).Scan(&last); err != nil {
		return err
	}
	if day := now.In(h.Location).Format(dateLayout); last != "" && day <= last {
		return &Error{"day_closed", fmt.Sprintf("%s has already been closed, so nothing more can be added to it. "+
			"Check the date and time on this computer.", day)}
	}
	return nil
}

const dayCloseItemSelect = `SELECT b.id, b.ref, g.name, g.phone, r.number, b.check_in, b.check_out, b.source,
	(SELECT COALESCE(SUM(CASE WHEN f.kind = 'payment' THEN f.amount_kobo ELSE -f.amount_kobo END), 0)
	 FROM folio_lines f WHERE f.booking_id = b.id AND f.voided = 0 AND f.kind IN ('payment', 'refund')), b.arrived_at != ''
	FROM bookings b JOIN guests g ON g.id = b.guest_id JOIN rooms r ON r.id = b.room_id`

func dayCloseItems(ctx context.Context, q reader, where string, args ...any) ([]DayCloseItem, error) {
	rows, err := q.QueryContext(ctx, dayCloseItemSelect+" WHERE "+where+" ORDER BY b.check_in, r.number LIMIT 500", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayCloseItem{}
	for rows.Next() {
		var it DayCloseItem
		if err := rows.Scan(&it.id, &it.Ref, &it.Guest, &it.Phone, &it.Room, &it.CheckIn, &it.CheckOut, &it.Source,
			&it.PaidKobo, &it.Waiting); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Guests due to arrive on or before the day who never checked in.
func notArrived(ctx context.Context, q reader, date string) ([]DayCloseItem, error) {
	return dayCloseItems(ctx, q, "b.status = 'confirmed' AND b.check_in <= ?", date)
}

// Guests still in who should have left on or before the day.
func overstayed(ctx context.Context, q reader, date string) ([]DayCloseItem, error) {
	return dayCloseItems(ctx, q, "b.status = 'checked_in' AND b.check_out <= ?", date)
}

// DayClosePreview shows the next day to close and what closing it will do.
func (h *Hotel) DayClosePreview(ctx context.Context) (DayClosePreview, error) {
	today := h.Today()
	next, last, err := nextToClose(ctx, h.db, today)
	if err != nil {
		return DayClosePreview{}, err
	}
	p := DayClosePreview{Date: next, LastClosed: last, Ready: next < today,
		NotArrived: []DayCloseItem{}, Overstays: []DayCloseItem{}}
	// Before a day is over its guests may still arrive or leave, so the lists
	// only mean something for a day that can be closed.
	if p.Ready {
		p.Behind = daysBetween(next, today)
		if p.NotArrived, err = notArrived(ctx, h.db, next); err != nil {
			return p, err
		}
		if p.Overstays, err = overstayed(ctx, h.db, next); err != nil {
			return p, err
		}
	}
	if err := h.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM orders WHERE status = 'open'`).Scan(&p.OpenOrders); err != nil {
		return p, err
	}
	p.Totals, err = h.Report(ctx, next, addDays(next, 1))
	return p, err
}

// CloseDay closes req.Date: it must be the next day to close, and over.
func (h *Hotel) CloseDay(ctx context.Context, req CloseDayRequest) (DayClose, error) {
	if _, err := time.Parse(dateLayout, req.Date); err != nil {
		return DayClose{}, invalid("date must look like 2026-12-31")
	}
	by := strings.TrimSpace(req.By.Name)
	if by == "" {
		by = "system"
	}
	var c DayClose
	err := h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		today := now.In(h.Location).Format(dateLayout)
		next, last, err := nextToClose(ctx, tx, today)
		if err != nil {
			return err
		}
		switch {
		case req.Date < next && last == "":
			return &Error{"bad_state", "the first day you can close is " + next + ", yesterday"}
		case req.Date < next:
			return &Error{"bad_state", req.Date + " has already been closed"}
		case req.Date > next:
			return &Error{"bad_state", "close " + next + " first: days are closed in order"}
		case req.Date >= today:
			return &Error{"bad_state", "a day can only be closed once it is over, from midnight"}
		}

		waiting, err := notArrived(ctx, tx, req.Date)
		if err != nil {
			return err
		}
		pick := map[string]bool{}
		for _, ref := range req.NoShows {
			pick[strings.TrimSpace(ref)] = true
		}
		c = DayClose{Date: req.Date, ClosedBy: by, Automatic: req.Automatic, CreatedAt: ts(now),
			NoShows: []DayCloseItem{}, NotArrived: []DayCloseItem{}}
		for _, it := range waiting {
			unpaid := req.NoShowUnpaid && it.PaidKobo <= 0 && !it.Waiting // someone who came is not a no-show
			if !pick[it.Ref] && !unpaid {
				c.NotArrived = append(c.NotArrived, it)
				continue
			}
			delete(pick, it.Ref)
			if _, err := tx.Exec(`UPDATE bookings SET status = 'no_show', hold_expires_at = NULL, updated_at = ?
				WHERE id = ? AND status = 'confirmed'`, ts(now), it.id); err != nil {
				return err
			}
			if err := keepOnCancel(tx, now, it.id); err != nil { // the cancellation rule (T64)
				return err
			}
			if err := logChange(tx, now, "bookings", it.id); err != nil {
				return err
			}
			c.NoShows = append(c.NoShows, it)
		}
		for ref := range pick {
			return &Error{"conflict", ref + " is no longer waiting to arrive. Look at the list again."}
		}
		if c.Overstays, err = overstayed(ctx, tx, req.Date); err != nil {
			return err
		}
		if c.Totals, err = h.report(ctx, tx, req.Date, addDays(req.Date, 1)); err != nil {
			return err
		}

		totals, _ := json.Marshal(c.Totals)
		noShows, _ := json.Marshal(c.NoShows)
		left, _ := json.Marshal(c.NotArrived)
		over, _ := json.Marshal(c.Overstays)
		res, err := tx.Exec(`INSERT INTO day_closes (date, closed_by, automatic, totals, no_shows, not_arrived, overstays, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, c.Date, c.ClosedBy, c.Automatic, string(totals), string(noShows), string(left),
			string(over), c.CreatedAt)
		if err != nil {
			return err
		}
		c.ID, _ = res.LastInsertId()
		if err := logChange(tx, now, "day_closes", c.ID); err != nil {
			return err
		}
		return h.overstayEvent(tx, now, c)
	})
	return c, err
}

// AuditText is the activity log entry for a close.
func (c DayClose) AuditText() string {
	refs := make([]string, len(c.NoShows))
	for i, it := range c.NoShows {
		refs[i] = it.Ref
	}
	s := fmt.Sprintf("%d no-show(s)", len(c.NoShows))
	if len(refs) > 0 {
		s += " (" + strings.Join(refs, ", ") + ")"
	}
	return s + fmt.Sprintf(", %d not arrived left open, %d overstay(s)", len(c.NotArrived), len(c.Overstays))
}

const dayCloseSelect = `SELECT id, date, closed_by, automatic, totals, no_shows, not_arrived, overstays, created_at FROM day_closes`

func scanDayClose(s interface{ Scan(...any) error }) (DayClose, error) {
	var c DayClose
	var totals, noShows, left, over string
	if err := s.Scan(&c.ID, &c.Date, &c.ClosedBy, &c.Automatic, &totals, &noShows, &left, &over, &c.CreatedAt); err != nil {
		return c, err
	}
	for _, f := range []struct {
		raw string
		v   any
	}{{totals, &c.Totals}, {noShows, &c.NoShows}, {left, &c.NotArrived}, {over, &c.Overstays}} {
		if err := json.Unmarshal([]byte(f.raw), f.v); err != nil {
			return c, err
		}
	}
	return c, nil
}

// DayCloseFor returns the close of one day, or ErrNotFound.
func (h *Hotel) DayCloseFor(ctx context.Context, date string) (DayClose, error) {
	c, err := scanDayClose(h.db.QueryRowContext(ctx, dayCloseSelect+" WHERE date = ?", date))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// DayCloses lists the most recent closes first.
func (h *Hotel) DayCloses(ctx context.Context, limit int) ([]DayClose, error) {
	if limit <= 0 || limit > 400 {
		limit = 60
	}
	rows, err := h.db.QueryContext(ctx, dayCloseSelect+" ORDER BY date DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayClose{}
	for rows.Next() {
		c, err := scanDayClose(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DayClosesPage is every closed day, newest first, a page at a time (T105).
func (h *Hotel) DayClosesPage(ctx context.Context, page, size int) (Paged[DayClose], error) {
	i := strings.Index(dayCloseSelect, "FROM day_closes")
	return onePage(ctx, h.db, dayCloseSelect[:i], dayCloseSelect[i:], `1 = 1`, `date DESC, id DESC`, nil, page, size,
		func(rows *sql.Rows) (DayClose, error) { return scanDayClose(rows) })
}

// DayCloseSettings returns the automatic close settings (off by default).
func (h *Hotel) DayCloseSettings(ctx context.Context) (DayCloseSettings, error) {
	s := DayCloseSettings{Time: "02:00"}
	auto, err := h.Meta(ctx, "day_close_auto")
	if err != nil {
		return s, err
	}
	at, err := h.Meta(ctx, "day_close_time")
	if err != nil {
		return s, err
	}
	noShow, err := h.Meta(ctx, "day_close_no_show_unpaid")
	if err != nil {
		return s, err
	}
	s.Auto = auto == "1"
	s.NoShowUnpaid = noShow != "0" // on unless switched off
	if at != "" {
		s.Time = at
	}
	return s, nil
}

// SetDayCloseSettings saves the automatic close settings.
func (h *Hotel) SetDayCloseSettings(ctx context.Context, s DayCloseSettings) (DayCloseSettings, error) {
	if _, err := time.Parse("15:04", s.Time); err != nil || len(s.Time) != 5 || s.Time >= "12:00" {
		return s, invalid("the automatic close runs after midnight: choose a time from 00:00 to 11:59")
	}
	auto, noShow := "0", "0"
	if s.Auto {
		auto = "1"
	}
	if s.NoShowUnpaid {
		noShow = "1"
	}
	if err := h.SetMeta(ctx, "day_close_auto", auto); err != nil {
		return s, err
	}
	if err := h.SetMeta(ctx, "day_close_no_show_unpaid", noShow); err != nil {
		return s, err
	}
	return s, h.SetMeta(ctx, "day_close_time", s.Time)
}

// AutoClose closes every day that is over and not yet closed, when the hotel
// has switched the automatic close on and its time has come. It is cheap to
// call often: with the close off, or nothing to do, it only reads settings.
func (h *Hotel) AutoClose(ctx context.Context) ([]DayClose, error) {
	now := h.Now().In(h.Location)
	h.closeMu.Lock()
	wait, seq := now.Before(h.closeNext), h.closeSeq
	h.closeMu.Unlock()
	if wait {
		return nil, nil
	}
	set, err := h.DayCloseSettings(ctx)
	if err != nil {
		return nil, err
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, h.Location)
	if !set.Auto {
		h.closeAgain(seq, midnight) // or when someone switches it on: SetMeta
		return nil, nil
	}
	if now.Format("15:04") < set.Time {
		at, _ := time.Parse("15:04", set.Time)
		h.closeAgain(seq, time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, h.Location))
		return nil, nil
	}
	today := now.Format(dateLayout)
	system := Actor{Name: "system"}
	var out []DayClose
	for range MaxAutoCatchUp {
		next, _, err := nextToClose(ctx, h.db, today)
		if err != nil {
			return out, err
		}
		if next >= today {
			h.closeAgain(seq, midnight) // every day so far is closed
			return out, nil
		}
		c, err := h.CloseDay(ctx, CloseDayRequest{Date: next, By: system, Automatic: true, NoShowUnpaid: set.NoShowUnpaid})
		if err != nil {
			return out, err
		}
		if err := h.Audit(ctx, system, "day_closed", c.Date, "automatic close: "+c.AuditText()); err != nil {
			return out, err
		}
		out = append(out, c)
	}
	return out, nil
}

// closeAgain says when AutoClose must look again, unless the settings it
// read (seq) have been changed since.
func (h *Hotel) closeAgain(seq int, at time.Time) {
	h.closeMu.Lock()
	defer h.closeMu.Unlock()
	if seq == h.closeSeq {
		h.closeNext = at
	}
}
