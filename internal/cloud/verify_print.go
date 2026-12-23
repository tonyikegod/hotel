package cloud

// Checking a printed guest register (T132). The QR code on every register
// PDF leads here, at the hotel's own address. The page says whether ghms.ng
// knows the code and, if so, which hotel made the document, for which
// night, when, by whom, how many guests and its fingerprint, for the reader
// to compare with the paper. It shows no guest's details.

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"hms/internal/hotel"
)

var printCodeShape = regexp.MustCompile(`^[A-Z2-9]{10}$`)

func (s *Server) verifyPrint(w http.ResponseWriter, r *http.Request, t Tenant, prefix, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	data := map[string]any{"Title": "Check a guest register · " + t.Name, "Hotel": t.Name, "Code": code, "Page": prefix + "/"}
	if !printCodeShape.MatchString(code) || !s.limiter.allow("verify|"+s.clientIP(r)) {
		data["Found"] = false
		s.page(w, http.StatusNotFound, "verify", data)
		return
	}
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	p, err := h.RegisterPrint(r.Context(), code)
	if errors.Is(err, hotel.ErrNotFound) {
		data["Found"], data["Edge"] = false, t.Mode == "edge"
		s.page(w, http.StatusNotFound, "verify", data)
		return
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	made, _ := time.Parse(time.RFC3339, p.CreatedAt)
	what := "Daily guest register for the night of " + longDay(p.Night)
	if p.Kind == "arrivals" {
		what = "Guest register of arrivals from " + longDay(p.From) + " to " + longDay(p.To)
	}
	data["Found"], data["What"], data["Made"], data["By"] = true, what, made.In(lagos()).Format("Monday 2 January 2006 at 3:04 pm"), p.PreparedBy
	data["Guests"], data["Bookings"], data["Fingerprint"] = strconv.Itoa(p.Guests), strconv.Itoa(p.Bookings), p.Fingerprint
	s.page(w, http.StatusOK, "verify", data)
}

func longDay(d string) string {
	if t, err := time.Parse("2006-01-02", d); err == nil {
		return t.Format("Monday 2 January 2006")
	}
	return d
}
