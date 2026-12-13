package staffapi

import (
	"context"
	"fmt"
	"hms/internal/hotel"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func (a *API) service(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	v, e := a.o.Hotel.ServiceBoard(r.Context(), st.ID)
	a.ok(w, v, e)
}
func (a *API) recentServed(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	v, e := a.o.Hotel.RecentServed(r.Context())
	a.ok(w, v, e)
}
func (a *API) dispatch(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Status string `json:"status"`
	}
	if e := readJSON(w, r, &req); e != nil {
		a.fail(w, e)
		return
	}
	e := a.o.Hotel.RunDish(r.Context(), pathID(r, "id"), req.Status, actor(st))
	if e == nil {
		a.record(r, st, "room_service", r.PathValue("id"), req.Status)
	}
	a.ok(w, req, e)
}
func (a *API) kitchenReport(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	date := r.URL.Query().Get("date")
	if date == "" {
		date = a.o.Hotel.Today()
	}
	v, e := a.o.Hotel.KitchenReport(r.Context(), date)
	if e != nil || r.URL.Query().Get("csv") == "" {
		a.ok(w, v, e)
		return
	}
	var rows [][]cell
	for _, s := range v {
		rows = append(rows, []cell{text(s.Hour), text(s.Item), count(s.Count), count(s.Seconds)})
	}
	writeCSV(w, "kitchen-"+date+".csv", []string{"Sent (Lagos)", "Item", "Quantity", "Average seconds to ready"}, rows)
}
func printerKey(id int64) string { return fmt.Sprintf("kitchen_printer_%d", id) }
func (a *API) printer(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	if a.o.TenantID != 0 {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "Network printers require a hotel PC"})
		return
	}
	id := pathID(r, "id")
	var p struct {
		IP string `json:"ip"`
	}
	if r.Method == http.MethodGet {
		ip, e := a.o.Hotel.Meta(r.Context(), printerKey(id))
		p.IP = ip
		a.ok(w, p, e)
		return
	}
	if e := readJSON(w, r, &p); e != nil {
		a.fail(w, e)
		return
	}
	p.IP = strings.TrimSpace(p.IP)
	if id <= 0 || p.IP != "" && !net.ParseIP(p.IP).IsPrivate() {
		a.fail(w, &hotel.Error{Code: "invalid", Msg: "Use the printer's private network IP address or leave blank"})
		return
	}
	e := a.o.Hotel.SetMeta(r.Context(), printerKey(id), p.IP)
	if e == nil {
		a.record(r, st, "kitchen_printer", r.PathValue("id"), "")
	}
	a.ok(w, p, e)
}

// Printing happens after commit. Only the quantity just added is sent.
func (a *API) printDish(ctx context.Context, o *hotel.Order, item int64, qty int, note string) {
	if a.o.TenantID != 0 {
		return
	}
	ip, e := a.o.Hotel.Meta(ctx, printerKey(o.OutletID))
	if e != nil || !net.ParseIP(ip).IsPrivate() {
		return
	}
	for _, l := range o.Lines {
		if l.MenuItemID != item || l.Voided || l.KitchenStatus == "none" || l.Note != strings.TrimSpace(note) {
			continue
		}
		clean := func(s string) string {
			return strings.Map(func(c rune) rune {
				if c < 32 || c > 126 {
					return ' '
				}
				return c
			}, s)
		}
		ticket := fmt.Sprintf("KITCHEN  %s\n%s  %s\n%s\n%d x %s\n%s\n", clean(o.Ref), clean(o.Outlet), clean(o.TableName), clean(o.Label), qty, clean(l.Name), clean(note))
		if sendTicket(ctx, net.JoinHostPort(ip, "9100"), ticket) != nil {
			o.BrowserTicket = ticket
		}
		return
	}
}
func sendTicket(ctx context.Context, addr, ticket string) error {
	deadline := time.Now().Add(1200 * time.Millisecond)
	d := net.Dialer{Deadline: deadline}
	c, e := d.DialContext(ctx, "tcp", addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = c.SetWriteDeadline(deadline); e != nil {
		return e
	}
	_, e = io.WriteString(c, "\x1b@\x1b!\x10"+ticket+"\n\n\n\x1dV\x00")
	return e
}
