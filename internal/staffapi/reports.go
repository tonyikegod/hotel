package staffapi

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"hms/internal/hotel"
)

// ---- JSON reports (admin) ----

func (a *API) paymentsReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.PaymentsByDay(r.Context(), from, to)
	a.ok(w, rep, err)
}

func (a *API) salesReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Sales(r.Context(), from, to)
	a.ok(w, rep, err)
}

func (a *API) stockReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	rep, err := a.o.Hotel.StockValue(r.Context())
	a.ok(w, rep, err)
}

func (a *API) taxReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Taxes(r.Context(), from, to)
	a.ok(w, rep, err)
}

func (a *API) sourcesReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	from, to := monthRange(a.o.Hotel, r)
	rep, err := a.o.Hotel.Sources(r.Context(), from, to)
	a.ok(w, rep, err)
}

// ---- CSV downloads ----
//
// The files are made for Excel: UTF-8 with a byte-order mark (so ₦ and
// accented names show), CRLF line ends, amounts as plain naira numbers with
// two decimals (so they add up), and a total row. Text that Excel would run
// as a formula (=, +, -, @ at the start) is prefixed with an apostrophe.

type cell struct {
	v   string
	num bool
}

func text(s string) cell { return cell{v: s} }
func count(n int) cell   { return cell{v: strconv.Itoa(n), num: true} }
func naira(k int64) cell { return cell{v: nairaPlain(k), num: true} }
func pct(f float64) cell { return cell{v: strconv.FormatFloat(f, 'f', 1, 64), num: true} }
func qty(f float64) cell { return cell{v: strconv.FormatFloat(f, 'f', -1, 64), num: true} }

// nairaPlain writes kobo as naira with two decimals: 1234550 → "12345.50".
func nairaPlain(k int64) string {
	sign := ""
	if k < 0 {
		sign, k = "-", -k
	}
	return fmt.Sprintf("%s%d.%02d", sign, k/100, k%100)
}

func safeText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func writeCSV(w http.ResponseWriter, filename string, head []string, rows [][]cell) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte("\xEF\xBB\xBF"))
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	cw.Write(head)
	for _, row := range rows {
		rec := make([]string, len(row))
		for i, c := range row {
			if c.num {
				rec[i] = c.v
			} else {
				rec[i] = safeText(c.v)
			}
		}
		cw.Write(rec)
	}
	cw.Flush()
}

// periodName names a file: "2026-11" for a whole month, else the dates.
func periodName(from, to string) string {
	if len(from) == 10 && strings.HasSuffix(from, "-01") && len(to) == 10 && strings.HasSuffix(to, "-01") {
		y, _ := strconv.Atoi(from[:4])
		m, _ := strconv.Atoi(from[5:7])
		y2, m2 := y, m+1
		if m2 == 13 {
			y2, m2 = y+1, 1
		}
		if to == fmt.Sprintf("%04d-%02d-01", y2, m2) {
			return from[:7]
		}
	}
	return from + " to " + to
}

var methodNames = map[string]string{"cash": "Cash", "pos": "POS / card", "transfer": "Bank transfer",
	"opay": "OPay", "kora": "Kora", "monnify": "Monnify", "flutterwave": "Flutterwave", "paystack": "Paystack (online)", "other": "Other", "room": "Charged to room"}

func methodName(m string) string {
	if n, ok := methodNames[m]; ok {
		return n
	}
	return m
}

var sourceNames = map[string]string{"online": "Booked online", "walk_in": "Walk-in", "reservation": "Reserved at the desk"}

var statusNames = map[string]string{"checked_out": "Checked out", "cancelled": "Cancelled", "no_show": "No-show"}

func rateName(bp int) string {
	return strings.TrimSuffix(strings.TrimSuffix(strconv.FormatFloat(float64(bp)/100, 'f', 2, 64), "0"), ".0") + "%"
}

// reportCSV serves /reports/csv/{name}.
func (a *API) reportCSV(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	h, ctx := a.o.Hotel, r.Context()
	from, to := monthRange(h, r)
	period := periodName(from, to)
	name := r.PathValue("name")
	switch name {
	case "rooms":
		s, err := h.Report(ctx, from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		var rows [][]cell
		for _, d := range s.Daily {
			var adr, revpar int64
			if d.Sold > 0 {
				adr = d.RevenueKobo / int64(d.Sold)
			}
			if s.Rooms > 0 {
				revpar = d.RevenueKobo / int64(s.Rooms)
			}
			rows = append(rows, []cell{text(d.Date), count(d.Sold), count(s.Rooms), pct(d.OccupancyPct),
				naira(d.RevenueKobo), naira(adr), naira(revpar)})
		}
		rows = append(rows, []cell{text("Total"), count(s.SoldRoomNights), count(s.AvailableRoomNights), pct(s.OccupancyPct),
			naira(s.RevenueKobo), naira(s.ADRKobo), naira(s.RevPARKobo)})
		writeCSV(w, "Rooms "+period+".csv", []string{"Date", "Rooms sold", "Rooms available", "Occupancy %",
			"Room revenue (₦)", "Average rate (₦)", "RevPAR (₦)"}, rows)

	case "payments":
		p, err := h.PaymentsByDay(ctx, from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		head := []string{"Date"}
		for _, m := range p.Methods {
			head = append(head, methodName(m)+" (₦)")
		}
		head = append(head, "Total (₦)")
		var rows [][]cell
		for _, d := range p.Days {
			row := []cell{text(d.Date)}
			for _, m := range p.Methods {
				row = append(row, naira(d.ByMethod[m]))
			}
			rows = append(rows, append(row, naira(d.TotalKobo)))
		}
		total := []cell{text("Total")}
		for _, m := range p.Methods {
			total = append(total, naira(p.ByMethod[m]))
		}
		rows = append(rows, append(total, naira(p.TotalKobo)))
		writeCSV(w, "Money received "+period+".csv", head, rows)

	case "sales-items", "sales-outlets", "sales-staff", "sales-methods":
		s, err := h.Sales(ctx, from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		var rows [][]cell
		switch name {
		case "sales-items":
			qtyTotal := 0
			for _, l := range s.ByItem {
				rows = append(rows, []cell{text(l.Outlet), text(l.Category), text(l.Name), count(l.Qty), count(l.Orders), naira(l.Kobo)})
				qtyTotal += l.Qty
			}
			rows = append(rows, []cell{text("Total"), text(""), text(""), count(qtyTotal), count(s.Orders), naira(s.TotalKobo)})
			writeCSV(w, "Sales by item "+period+".csv", []string{"Outlet", "Category", "Item", "Quantity", "Orders", "Sales (₦)"}, rows)
		default:
			list, title, col := s.ByOutlet, "Sales by outlet ", "Outlet"
			if name == "sales-staff" {
				list, title, col = s.ByStaff, "Sales by staff ", "Served by"
			}
			if name == "sales-methods" {
				list, title, col = s.ByMethod, "Sales by payment ", "Paid by"
			}
			for _, l := range list {
				label := l.Name
				if name == "sales-methods" {
					label = methodName(l.Name)
				}
				rows = append(rows, []cell{text(label), count(l.Orders), naira(l.Kobo)})
			}
			rows = append(rows, []cell{text("Total"), count(s.Orders), naira(s.TotalKobo)})
			writeCSV(w, title+period+".csv", []string{col, "Orders", "Sales (₦)"}, rows)
		}

	case "stock":
		s, err := h.StockValue(ctx)
		if err != nil {
			a.fail(w, err)
			return
		}
		var rows [][]cell
		for _, l := range s.Items {
			low := ""
			if l.Low {
				low = "Low"
			}
			rows = append(rows, []cell{text(l.Name), text(l.Unit), qty(l.OnHand), naira(l.CostKobo), naira(l.ValueKobo), text(low)})
		}
		rows = append(rows, []cell{text("Total"), text(""), text(""), text(""), naira(s.TotalKobo), text("")})
		writeCSV(w, "Stock value "+h.Today()+".csv", []string{"Item", "Unit", "On hand", "Cost price (₦)", "Value (₦)", ""}, rows)

	case "taxes", "tax-bills":
		t, err := h.Taxes(ctx, from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		if name == "taxes" {
			var rows [][]cell
			for _, x := range t.Taxes {
				rows = append(rows, []cell{text(x.Name), text(rateName(x.RateBP)), naira(x.BaseKobo), naira(x.AmountKobo), count(x.Bills)})
			}
			for _, x := range t.Bar {
				rows = append(rows, []cell{text(x.Name + " inside bar and restaurant prices"), text(rateName(x.RateBP)), naira(x.SalesKobo),
					naira(x.AmountKobo), text("")})
			}
			rows = append(rows, []cell{text("Total"), text(""), text(""), naira(t.TaxKobo + t.BarTaxKobo), count(t.TaxedBills)})
			writeCSV(w, "Tax "+period+".csv", []string{"Tax", "Rate", "Charged on (₦)", "Tax (₦)", "Bills"}, rows)
			return
		}
		head := []string{"Closed", "Booking", "Guest", "Room", "Check-in", "Check-out", "Status",
			"Room (₦)", "Other charges (₦)", "Discounts (₦)"}
		type taxCol struct {
			name string
			bp   int
		}
		var cols []taxCol
		for _, x := range t.Taxes {
			cols = append(cols, taxCol{x.Name, x.RateBP})
			head = append(head, x.Name+" "+rateName(x.RateBP)+" (₦)")
		}
		head = append(head, "Tax total (₦)", "Bill total (₦)")
		var rows [][]cell
		for _, b := range t.Bills {
			row := []cell{text(b.Closed), text(b.Ref), text(b.Guest), text(b.Room), text(b.CheckIn), text(b.CheckOut),
				text(statusNames[b.Status]), naira(b.RoomKobo), naira(b.ChargesKobo), naira(b.DiscountsKobo)}
			for _, c := range cols {
				var v int64
				for _, x := range b.Taxes {
					if x.Name == c.name && x.RateBP == c.bp {
						v += x.AmountKobo
					}
				}
				row = append(row, naira(v))
			}
			rows = append(rows, append(row, naira(b.TaxKobo), naira(b.TotalKobo)))
		}
		total := []cell{text("Total"), text(""), text(""), text(""), text(""), text(""), text(""),
			naira(t.RoomKobo), naira(t.ChargesKobo), naira(t.DiscountsKobo)}
		for _, x := range t.Taxes {
			total = append(total, naira(x.AmountKobo))
		}
		rows = append(rows, append(total, naira(t.TaxKobo), naira(t.TotalKobo)))
		writeCSV(w, "Tax by bill "+period+".csv", head, rows)

	case "sources":
		s, err := h.Sources(ctx, from, to)
		if err != nil {
			a.fail(w, err)
			return
		}
		var rows [][]cell
		var nights, cancelled int
		var kobo int64
		for _, l := range s.Lines {
			rows = append(rows, []cell{text(sourceNames[l.Source]), count(l.Bookings), count(l.Nights), naira(l.RoomKobo), count(l.Cancelled)})
			nights += l.Nights
			kobo += l.RoomKobo
			cancelled += l.Cancelled
		}
		rows = append(rows, []cell{text("Total"), count(s.Bookings), count(nights), naira(kobo), count(cancelled)})
		writeCSV(w, "Booking sources "+period+".csv", []string{"Source", "Bookings", "Nights", "Room revenue (₦)",
			"Cancelled or no-show"}, rows)

	default:
		a.fail(w, hotel.ErrNotFound)
	}
}
