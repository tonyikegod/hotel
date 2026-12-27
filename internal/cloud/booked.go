package cloud

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hms/internal/hotel"
)

// bookedPage is what a guest sees once a booking is confirmed (T160): the
// code, the rooms, and what to do next.
func (s *Server) bookedPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix string, b hotel.Booking, paid bool) {
	ctx := r.Context()
	c := s.contactFor(ctx, t)
	data := map[string]any{"Tenant": t, "Booking": b, "Base": prefix + "/", "Paid": paid, "Contact": c}
	if b.CheckIn != "" { // a hotel PC's booking can be a second away from our copy
		if link := s.receiptLink(ctx, t.ID, b.Ref); link != "" {
			data["Manage"] = link
		}
		if h, err := s.hotelDB(t); err == nil {
			if until, still, err := h.FreeCancelUntil(ctx, b.CheckIn); err == nil && still {
				data["FreeUntil"] = until.In(lagos()).Format("Mon 2 Jan, 3:04pm")
			}
		}
		// For the others in the party: no code, nothing private.
		text := fmt.Sprintf("We are staying at %s from %s to %s.", t.Name, prettyDate(b.CheckIn), prettyDate(b.CheckOut))
		if c.CheckInTime != "" {
			text += " Check-in is from " + c.CheckInTime + "."
		}
		if c.Address != "" {
			text += " Address: " + c.Address + "."
		}
		data["Tell"] = "https://wa.me/?text=" + url.QueryEscape(text+" "+s.HotelURL(t.Slug))
	}
	var lat, lng float64
	if s.control.db.QueryRowContext(ctx, `SELECT lat_e6,lng_e6 FROM tenants WHERE id=? AND lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL`, t.ID).Scan(&lat, &lng) == nil {
		data["Directions"] = fmt.Sprintf("https://www.google.com/maps/dir/?api=1&destination=%f,%f", lat/1e6, lng/1e6)
	}
	s.page(w, http.StatusOK, "booked", data)
}

// stayCalendar is the stay as a calendar file, for the guest's phone.
func (s *Server) stayCalendar(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	rc, err := s.receipt(r.Context(), r.PathValue("token"))
	if err != nil || rc.Booking.Status == "cancelled" || rc.Booking.Status == "no_show" {
		http.NotFound(w, r)
		return
	}
	b := rc.Booking
	// Text in a calendar file: commas, semicolons and new lines are escaped,
	// and a long line goes on in the next, after a space.
	esc := strings.NewReplacer(`\`, `\\`, ",", `\,`, ";", `\;`, "\r", "", "\n", `\n`)
	var out strings.Builder
	line := func(s string) {
		n := 0
		for _, c := range s {
			if n += len(string(c)); n > 73 {
				out.WriteString("\r\n ")
				n = 1 + len(string(c))
			}
			out.WriteRune(c)
		}
		out.WriteString("\r\n")
	}
	about := "Booking " + b.Ref + ". " + b.RoomType + "."
	if rc.Contact.CheckInTime != "" {
		about += " Check-in from " + rc.Contact.CheckInTime + "."
	}
	if rc.Contact.CheckoutTime != "" {
		about += " Check-out by " + rc.Contact.CheckoutTime + "."
	}
	if rc.Contact.Phone != "" {
		about += " Hotel: " + rc.Contact.Phone + "."
	}
	for _, l := range []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//ghms.ng//Stay//EN", "BEGIN:VEVENT",
		"UID:" + b.Ref + "-" + fmt.Sprint(rc.Tenant.ID) + "@ghms.ng", "DTSTAMP:" + s.now().UTC().Format("20060102T150405Z"),
		"DTSTART;VALUE=DATE:" + strings.ReplaceAll(b.CheckIn, "-", ""), "DTEND;VALUE=DATE:" + strings.ReplaceAll(b.CheckOut, "-", ""),
		"SUMMARY:" + esc.Replace("Stay at "+rc.Tenant.Name), "LOCATION:" + esc.Replace(rc.Contact.Address),
		"DESCRIPTION:" + esc.Replace(about), "END:VEVENT", "END:VCALENDAR"} {
		line(l)
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="stay-`+b.Ref+`.ics"`)
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(out.String()))
}
