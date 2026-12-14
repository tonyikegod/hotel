package cloud

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
)

// The owner's daily email report and weekly digest (T30).
//
// One loop checks every hotel each ReportEvery (rule 13). A check is one
// query on the control database; a hotel's own database is opened only when
// one of its emails is due. Each email is claimed (by date) before it is
// sent, so it goes once; if sending fails the claim is given back and the
// next round tries again.
//
// The daily email covers the day before (the figures the hotel closed with,
// if it closed the day) and today's arrivals and departures, money still
// owed, low stock and power incidents. The weekly digest goes on Mondays
// (or the first round after, if the VPS was down) and compares Monday to
// Sunday with the week before.

func (s *Server) reportLoop(ctx context.Context) {
	tick := time.NewTicker(s.cfg.ReportEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if err := s.RunEmailReports(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("email reports", "err", err)
		}
	}
}

// reportWindow works out, for a moment, the date of today's daily email and
// the first day of the week the weekly digest covers.
func reportWindow(now time.Time) (today, weekStart string) {
	d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	monday := d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
	return d.Format("2006-01-02"), monday.AddDate(0, 0, -7).Format("2006-01-02")
}

// RunEmailReports sends every email that is due now. The loop calls it; tests
// call it directly with a fake clock.
func (s *Server) RunEmailReports(ctx context.Context) error {
	if !s.emailProvider().enabled() {
		return nil
	}
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	now := s.now().In(lagos())
	today, weekStart := reportWindow(now)
	clock := now.Format("15:04")
	all, err := s.control.AllReportPrefs(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if clock < p.SendAt {
			continue
		}
		daily := p.DailyOn && p.LastDaily != today
		weekly := p.WeeklyOn && p.LastWeekly != weekStart
		if !daily && !weekly {
			continue
		}
		t, err := s.control.TenantByID(ctx, p.TenantID)
		if err != nil || billingSuspended(t) {
			continue // emails stop while the subscription is unpaid, like alerts
		}
		// A hotel that signed up today has nothing to report yet, and one
		// that signed up during the week gets its first digest next week.
		joined := today
		if c, err := time.Parse(time.RFC3339, t.CreatedAt); err == nil {
			joined = c.In(lagos()).Format("2006-01-02")
		}
		daily = daily && joined < today
		weekly = weekly && joined <= weekStart
		if !daily && !weekly {
			continue
		}
		to, err := s.control.OwnerEmail(ctx, t.ID)
		if err != nil || !strings.Contains(to, "@") {
			continue
		}
		h, err := s.hotelDB(t)
		if err != nil {
			s.log.Error("email report", "hotel", t.Slug, "err", err)
			continue
		}
		if daily {
			s.sendReport(ctx, t, to, "daily", today, p.LastDaily, func() (reportView, error) {
				return s.dailyReport(ctx, t, h, today)
			})
		}
		if weekly {
			s.sendReport(ctx, t, to, "weekly", weekStart, p.LastWeekly, func() (reportView, error) {
				return s.weeklyReport(ctx, t, h, weekStart)
			})
		}
	}
	return nil
}

func (s *Server) sendReport(ctx context.Context, t Tenant, to, kind, key, previous string, build func() (reportView, error)) {
	v, err := build()
	if err != nil {
		s.log.Error("email report", "hotel", t.Slug, "kind", kind, "err", err)
		return
	}
	ok, err := s.control.ClaimReport(ctx, t.ID, kind, key)
	if err != nil || !ok {
		return
	}
	text, html, err := renderReport(v)
	if err == nil {
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = s.track(t.ID, "email", "report_"+kind, s.emailProvider().SendHTML(sctx, to, "HMS", v.Subject, text, html))
		cancel()
	}
	if err != nil {
		s.log.Error("email report", "hotel", t.Slug, "kind", kind, "err", err)
		if err := s.control.UnclaimReport(context.WithoutCancel(ctx), t.ID, kind, key, previous); err != nil {
			s.log.Error("email report unclaim", "hotel", t.Slug, "err", err)
		}
		return
	}
	s.log.Info("email report sent", "hotel", t.Slug, "kind", kind, "for", key)
}

// reportView is one email, rendered both as HTML and as plain text.
type reportView struct {
	Subject  string
	Hotel    string
	Title    string
	Subtitle string
	Notes    []string // shown under the title: offline, day not closed, ...
	Stats    []reportStat
	Sections []reportSection
	Footer   []string // the hotel's address and phone
	Settings string   // where to change or stop these emails
}

type reportStat struct {
	Label, Value string
	Change       string // weekly digest: against the week before
	Good, Bad    bool   // colours the change
}

type reportSection struct {
	Title string
	Lines []string   // short sentences above the table
	Head  []string   // table headings
	Rows  [][]string // table rows; the last column is aligned right
	Empty string     // shown when there are no lines or rows
}

func (s *Server) reportBase(ctx context.Context, t Tenant, h *hotel.Hotel) reportView {
	v := reportView{Hotel: t.Name, Settings: strings.TrimRight(s.cfg.PublicURL, "/") + "/owner/"}
	if p, err := h.GetProfile(ctx); err == nil {
		for _, l := range []string{p.Address, p.Phone, p.Email} {
			if l = strings.TrimSpace(l); l != "" {
				v.Footer = append(v.Footer, l)
			}
		}
	}
	if t.Mode == "edge" && !s.hub.Online(t.ID) {
		v.Notes = append(v.Notes, "The hotel system is offline right now, so these figures are from its last sync.")
	}
	return v
}

const reportListMax = 10

func (s *Server) dailyReport(ctx context.Context, t Tenant, h *hotel.Hotel, today string) (reportView, error) {
	d, _ := time.Parse("2006-01-02", today)
	yesterday := d.AddDate(0, 0, -1).Format("2006-01-02")
	v := s.reportBase(ctx, t, h)
	v.Subject = t.Name + ": daily report for " + dayDate(yesterday)
	v.Title = "Daily report"
	v.Subtitle = prettyDate(yesterday)

	rep, err := h.Report(ctx, yesterday, today)
	if err != nil {
		return v, err
	}
	var closeLines []string
	if c, err := h.DayCloseFor(ctx, yesterday); err == nil {
		rep, closeLines = c.Totals, dayCloseLines(c)
	} else if !errors.Is(err, hotel.ErrNotFound) {
		return v, err
	} else if recent, _ := h.DayCloses(ctx, 1); len(recent) > 0 {
		closeLines = []string{"The day is not closed yet, so these figures may still change."}
	}
	v.Notes = append(v.Notes, closeLines...)
	v.Stats = []reportStat{
		{Label: "Occupancy", Value: fmt.Sprintf("%.0f%% (%d of %d rooms)", rep.OccupancyPct, rep.SoldRoomNights, rep.Rooms)},
		{Label: "Room revenue", Value: Naira(rep.RevenueKobo)},
	}
	if rep.PosSalesKobo > 0 {
		v.Stats = append(v.Stats, reportStat{Label: "Bar and restaurant", Value: Naira(rep.PosSalesKobo)})
	}
	v.Stats = append(v.Stats, reportStat{Label: "Money received", Value: Naira(sumPayments(rep.Payments))})
	if rep.Cancelled+rep.NoShows > 0 {
		v.Stats = append(v.Stats, reportStat{Label: "Cancelled / no-shows", Value: fmt.Sprintf("%d / %d", rep.Cancelled, rep.NoShows)})
	}
	if len(rep.Payments) > 0 {
		v.Sections = append(v.Sections, paymentsSection("Money received by method", rep.Payments))
	}

	tv, err := h.TodayView(ctx)
	if err != nil {
		return v, err
	}
	todaySec := reportSection{Title: "Today, " + dayDate(today),
		Lines: []string{fmt.Sprintf("%d arriving, %d leaving, %d in house.", len(tv.Arrivals), len(tv.Departures), tv.InHouse)}}
	if tv.OutOfOrder > 0 {
		todaySec.Lines = append(todaySec.Lines, fmt.Sprintf("%d room(s) out of order.", tv.OutOfOrder))
	}
	if len(tv.Arrivals)+len(tv.Departures) > 0 {
		todaySec.Head = []string{"", "Guest", "Room", "Stay"}
		add := func(label string, list []hotel.Booking) {
			for i, b := range list {
				if i == reportListMax {
					todaySec.Rows = append(todaySec.Rows, []string{label, fmt.Sprintf("+%d more", len(list)-i), "", ""})
					break
				}
				todaySec.Rows = append(todaySec.Rows, []string{label, b.Guest.Name, b.RoomNumber,
					dayDate(b.CheckIn) + " to " + dayDate(b.CheckOut)})
			}
		}
		add("Arriving", tv.Arrivals)
		add("Leaving", tv.Departures)
	}
	v.Sections = append(v.Sections, todaySec)

	owed, total, err := h.MoneyOwed(ctx)
	if err != nil {
		return v, err
	}
	owedSec := reportSection{Title: "Money still owed", Empty: "No guest owes money."}
	if len(owed) > 0 {
		owedSec.Lines = []string{fmt.Sprintf("%d guest(s) owe %s in total.", len(owed), Naira(total))}
		owedSec.Head = []string{"Guest", "Room", "Status", "Owes"}
		for i, o := range owed {
			if i == reportListMax {
				owedSec.Rows = append(owedSec.Rows, []string{fmt.Sprintf("+%d more", len(owed)-i), "", "", ""})
				break
			}
			status := "In house"
			if o.Booking.Status == "checked_out" {
				status = "Left " + dayDate(o.Booking.CheckOut)
			}
			owedSec.Rows = append(owedSec.Rows, []string{o.Booking.Guest.Name, o.Booking.RoomNumber, status, Naira(o.BalanceKobo)})
		}
	}
	v.Sections = append(v.Sections, owedSec)

	if n, _ := s.control.CountRefundsNeeded(ctx, t.ID); n > 0 {
		v.Sections = append(v.Sections, reportSection{Title: "Refunds waiting",
			Lines: []string{fmt.Sprintf("%d online payment(s) need refunding. See Online payments in your dashboard.", n)}})
	}

	low, err := h.LowStock(ctx)
	if err != nil {
		return v, err
	}
	if len(low) > 0 {
		sec := reportSection{Title: "Low stock", Head: []string{"Item", "Reorder at", "In stock"}}
		for i, it := range low {
			if i == reportListMax {
				sec.Rows = append(sec.Rows, []string{fmt.Sprintf("+%d more", len(low)-i), "", ""})
				break
			}
			sec.Rows = append(sec.Rows, []string{it.Name, trimFloat(it.ReorderLevel) + " " + it.Unit, trimFloat(it.OnHand) + " " + it.Unit})
		}
		v.Sections = append(v.Sections, sec)
	}

	if t.Mode == "edge" {
		sec, err := powerSection(ctx, h, d.In(lagos()).AddDate(0, 0, -1))
		if err != nil {
			return v, err
		}
		v.Sections = append(v.Sections, sec)
	}
	return v, nil
}

// powerSection lists power incidents still open and those opened since the
// start of yesterday (Lagos time).
func powerSection(ctx context.Context, h *hotel.Hotel, since time.Time) (reportSection, error) {
	sec := reportSection{Title: "Room power", Empty: "No power problems."}
	list, err := h.ListPowerIncidents(ctx, 100)
	if err != nil {
		return sec, err
	}
	cut := time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, lagos()).UTC().Format(time.RFC3339)
	open := 0
	for _, i := range list {
		if i.ResolvedAt != "" && i.OpenedAt < cut {
			continue
		}
		if len(sec.Rows) == reportListMax {
			sec.Rows = append(sec.Rows, []string{"More in the staff app", "", "", ""})
			break
		}
		if sec.Head == nil {
			sec.Head = []string{"Device", "Problem", "Since", "Now"}
		}
		where := i.DeviceName
		if i.RoomNumber != "" {
			where = "Room " + i.RoomNumber + ": " + i.DeviceName
		}
		problem := "Not answering"
		if i.Kind == "tamper" {
			problem = "On with no guest"
		}
		state := "Still open"
		if i.ResolvedAt != "" {
			state = "Resolved " + lagosClock(i.ResolvedAt)
		} else {
			open++
		}
		sec.Rows = append(sec.Rows, []string{where, problem, lagosClock(i.OpenedAt), state})
	}
	if open > 0 {
		sec.Lines = []string{fmt.Sprintf("%d problem(s) still open. Staff can see and resolve them on the Power page.", open)}
	}
	return sec, nil
}

func (s *Server) weeklyReport(ctx context.Context, t Tenant, h *hotel.Hotel, weekStart string) (reportView, error) {
	d, _ := time.Parse("2006-01-02", weekStart)
	weekEnd := d.AddDate(0, 0, 7).Format("2006-01-02")
	prevStart := d.AddDate(0, 0, -7).Format("2006-01-02")
	last := d.AddDate(0, 0, 6).Format("2006-01-02")
	v := s.reportBase(ctx, t, h)
	v.Subject = t.Name + ": weekly digest, " + dayDate(weekStart) + " to " + dayDate(last)
	v.Title = "Weekly digest"
	v.Subtitle = prettyDate(weekStart) + " to " + prettyDate(last) + ", compared with the week before"

	cur, err := h.Report(ctx, weekStart, weekEnd)
	if err != nil {
		return v, err
	}
	prev, err := h.Report(ctx, prevStart, weekStart)
	if err != nil {
		return v, err
	}
	money := func(label string, a, b int64) reportStat {
		st := reportStat{Label: label, Value: Naira(a)}
		st.Change, st.Good, st.Bad = pctChange(a, b, true)
		return st
	}
	count := func(label string, a, b int, upIsGood bool) reportStat {
		st := reportStat{Label: label, Value: strconv.Itoa(a)}
		st.Change, st.Good, st.Bad = countChange(a, b, upIsGood)
		return st
	}
	occ := reportStat{Label: "Occupancy", Value: fmt.Sprintf("%.0f%%", cur.OccupancyPct)}
	if diff := cur.OccupancyPct - prev.OccupancyPct; diff >= 0.5 {
		occ.Change, occ.Good = fmt.Sprintf("up %.0f points", diff), true
	} else if diff <= -0.5 {
		occ.Change, occ.Bad = fmt.Sprintf("down %.0f points", -diff), true
	} else {
		occ.Change = "same"
	}
	v.Stats = []reportStat{
		occ,
		count("Room nights sold", cur.SoldRoomNights, prev.SoldRoomNights, true),
		money("Room revenue", cur.RevenueKobo, prev.RevenueKobo),
		money("Average room rate", cur.ADRKobo, prev.ADRKobo),
		money("Revenue per available room", cur.RevPARKobo, prev.RevPARKobo),
		money("Money received", sumPayments(cur.Payments), sumPayments(prev.Payments)),
		count("Arrivals", cur.Arrivals, prev.Arrivals, true),
		count("Booked online", cur.OnlineArrivals, prev.OnlineArrivals, true),
		count("Cancelled", cur.Cancelled, prev.Cancelled, false),
		count("No-shows", cur.NoShows, prev.NoShows, false),
	}
	if cur.PosSalesKobo+prev.PosSalesKobo > 0 { // hotels without a bar don't need the line
		v.Stats = append(v.Stats[:5], append([]reportStat{money("Bar and restaurant", cur.PosSalesKobo, prev.PosSalesKobo)}, v.Stats[5:]...)...)
	}
	days := reportSection{Title: "Day by day", Head: []string{"Day", "Rooms sold", "Occupancy", "Room revenue"}}
	for _, ds := range cur.Daily {
		days.Rows = append(days.Rows, []string{dayDate(ds.Date), strconv.Itoa(ds.Sold),
			fmt.Sprintf("%.0f%%", ds.OccupancyPct), Naira(ds.RevenueKobo)})
	}
	v.Sections = append(v.Sections, days)
	if len(cur.Payments) > 0 {
		v.Sections = append(v.Sections, paymentsSection("Money received by method", cur.Payments))
	}
	if len(cur.PosByOutlet) > 0 {
		sec := reportSection{Title: "Bar and restaurant by outlet", Head: []string{"Outlet", "Sales"}}
		for _, name := range sortedKeys(cur.PosByOutlet) {
			sec.Rows = append(sec.Rows, []string{name, Naira(cur.PosByOutlet[name])})
		}
		v.Sections = append(v.Sections, sec)
	}
	return v, nil
}

func paymentsSection(title string, m map[string]int64) reportSection {
	sec := reportSection{Title: title, Head: []string{"Method", "Amount"}}
	for _, k := range sortedKeys(m) {
		sec.Rows = append(sec.Rows, []string{methodName(k), Naira(m[k])})
	}
	return sec
}

func methodName(m string) string {
	switch m {
	case "cash":
		return "Cash"
	case "pos", "card":
		return "Card (POS)"
	case "transfer":
		return "Bank transfer"
	case "flutterwave":
		return "Flutterwave"
	case "opay":
		return "OPay"
	case "monnify":
		return "Monnify"
	case "kora":
		return "Kora"
	case "paystack", "online":
		return "Online (Paystack)"
	}
	if m == "" {
		return "Other"
	}
	return strings.ToUpper(m[:1]) + m[1:]
}

func sumPayments(m map[string]int64) int64 {
	var n int64
	for _, v := range m {
		n += v
	}
	return n
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// pctChange describes a against b ("up 12%"); for money, more is better.
func pctChange(a, b int64, upIsGood bool) (string, bool, bool) {
	switch {
	case a == b:
		return "same", false, false
	case b == 0:
		return "none the week before", upIsGood, !upIsGood
	}
	pct := (a - b) * 100 / b
	if a > b {
		if pct == 0 {
			return "up a little", upIsGood, !upIsGood
		}
		return fmt.Sprintf("up %d%%", pct), upIsGood, !upIsGood
	}
	if pct == 0 {
		return "down a little", !upIsGood, upIsGood
	}
	return fmt.Sprintf("down %d%%", -pct), !upIsGood, upIsGood
}

func countChange(a, b int, upIsGood bool) (string, bool, bool) {
	switch {
	case a == b:
		return "same", false, false
	case a > b:
		return fmt.Sprintf("%d more", a-b), upIsGood, !upIsGood
	}
	return fmt.Sprintf("%d fewer", b-a), !upIsGood, upIsGood
}

func dayDate(s string) string {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return s
	}
	return t.Format("Mon 2 Jan")
}

// lagosClock shows a UTC timestamp in Lagos time: "Sat 12 Dec 09:12".
func lagosClock(ts string) string {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return ts
	}
	return t.In(lagos()).Format("Mon 2 Jan 15:04")
}
