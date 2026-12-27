package cloud

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"hms/internal/auth"
	"hms/internal/hotel"
	"hms/internal/link"
)

// Several rooms in one online booking (T160): GET /rooms chooses and prices
// them, POST /rooms/book books them. Like the hotel's page, it runs no script:
// each change is a plain form sent again. What is shown comes from the VPS
// copy; the hotel's own system holds all the rooms or none (hotel.HoldRooms).
//
// Bank transfer isn't offered here: a transfer waits hours for the hotel to
// see it, which would keep up to five rooms off sale on an unpaid promise.

// roomPick is one room on the page.
type roomPick struct {
	Num              int
	TypeID           int64
	Adults, Children int
	Room             *hotel.TypeAvailability // nil: that kind of room isn't sold online
	Problem          string                  // why it can't be booked as chosen
	Guest            string                  // who stays in it, if not the one booking
}

// roomPicks reads the rooms in a form: type, adults and children repeat, once
// for each room in order. A page being built up may lack some; a booking
// (whole) must have every one, and nothing else.
func roomPicks(f url.Values, whole bool) ([]roomPick, error) {
	n := 2
	if v := f.Get("n"); v != "" {
		n, _ = strconv.Atoi(v)
	}
	if n < 2 || n > hotel.MaxOnlineRooms || (whole && !f.Has("n")) {
		return nil, bad("Choose 2 to %d rooms. For more, please contact the hotel.", hotel.MaxOnlineRooms)
	}
	if whole && len(f["guest"]) > n {
		return nil, bad("Please check your rooms and try again.")
	}
	if whole && (len(f["n"]) != 1 || len(f["type"]) != n || len(f["adults"]) != n || len(f["children"]) != n) {
		return nil, bad("Please check your rooms and try again.")
	}
	out := make([]roomPick, n)
	for i := range out {
		p := roomPick{Num: i + 1, Adults: 1}
		var err error
		read := func(key string, low int, to *int) {
			if i >= len(f[key]) {
				return
			}
			v, e := strconv.Atoi(f[key][i])
			if e != nil || v < low || v > 20 {
				err = bad("Room %d needs 1 to 20 adults and 0 to 20 children.", i+1)
				return
			}
			*to = v
		}
		read("adults", 1, &p.Adults)
		read("children", 0, &p.Children)
		if err != nil {
			return nil, err
		}
		// On the page each room's kinds are one group of round buttons, so each
		// has its own name; a link or a booking gives them as a list.
		if v := f.Get(fmt.Sprintf("type%d", i+1)); v != "" && !whole {
			p.TypeID, _ = strconv.ParseInt(v, 10, 64)
		} else if i < len(f["type"]) {
			p.TypeID, _ = strconv.ParseInt(f["type"][i], 10, 64)
		}
		if i < len(f["guest"]) {
			p.Guest = clip(strings.Join(strings.Fields(f["guest"][i]), " "), 120)
		}
		out[i] = p
	}
	return out, nil
}

// splitParty shares a party over as few rooms (two or more, and no fewer than
// asked for) as can sleep it, each with an adult. Nothing if no number of rooms allowed online can.
func splitParty(adults, children, largest, asked int) []roomPick {
	for n := max(2, asked); n <= hotel.MaxOnlineRooms && n <= adults; n++ {
		if (adults+children+n-1)/n > largest {
			continue
		}
		out := make([]roomPick, n)
		for i := range out {
			out[i].Adults = adults / n
			if i < adults%n {
				out[i].Adults++
			}
		}
		for c, i := 0, n-1; c < children; i = (i + n - 1) % n { // the last rooms have the fewest adults
			if out[i].Adults+out[i].Children < largest {
				out[i].Children++
				c++
			}
		}
		return out
	}
	return nil
}

// roomsLink is the page with these rooms filled in.
func roomsLink(base, in, out string, picks []roomPick) string {
	q := url.Values{"check_in": {in}, "check_out": {out}}
	if len(picks) > 0 {
		q.Set("n", strconv.Itoa(len(picks)))
		for _, p := range picks {
			q.Add("adults", strconv.Itoa(p.Adults))
			q.Add("children", strconv.Itoa(p.Children))
		}
	}
	return base + "rooms?" + q.Encode()
}

// roomsPage shows the rooms chosen, what each costs, and the booking form
// once all of them can be booked.
func (s *Server) roomsPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix, errMsg string, status int) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	f := r.Form
	if f == nil {
		r.ParseForm()
		f = r.Form
	}
	in, out := nextStay(h, f.Get("check_in"), f.Get("check_out"))
	picks, err := roomPicks(f, false)
	if err != nil {
		if errMsg == "" {
			errMsg, status = err.Error(), http.StatusBadRequest
		}
		picks = []roomPick{{Num: 1, Adults: 1}, {Num: 2, Adults: 1}}
	}
	open, why := s.bookingOpen(t)
	c := s.contactFor(r.Context(), t)
	data := map[string]any{"Tenant": t, "Base": prefix + "/", "Open": open, "ClosedReason": why, "Contact": c,
		"CheckIn": in, "CheckOut": out, "Today": h.Today(), "N": len(picks), "Max": hotel.MaxOnlineRooms,
		"Form": r.PostForm, "PayOnline": s.payOnline(t), "RequestID": auth.RandomToken(12)}
	if rules, e := h.CancelRules(r.Context()); e == nil {
		data["Cancel"] = rules
	}
	if until, still, e := h.FreeCancelUntil(r.Context(), in); e == nil && still {
		data["FreeUntil"] = until.In(lagos()).Format("Mon 2 Jan, 3:04pm")
	}
	content, _ := s.publicContent(r.Context(), t, c)
	data["Photos"], data["Arrivals"] = content.RoomPhotos, arrivals
	opts, err := h.Availability(r.Context(), in, out, true)
	if err != nil && errMsg == "" {
		errMsg, status = err.Error(), statusFor(err)
	}
	total, taxes, ready := chooseRooms(picks, opts)
	data["Error"], data["Options"], data["Rooms"] = errMsg, opts, picks
	most := 2 // the longest list of guests worth offering
	for _, o := range opts {
		most = max(most, o.Capacity)
	}
	for _, p := range picks {
		most = max(most, p.Adults, p.Children)
	}
	data["UpTo"] = upTo(most)
	if ready {
		data["Bill"] = s.roomsBill(r.Context(), h, picks, in, out)
	}
	data["Total"], data["Taxes"], data["RoomTotal"], data["Ready"] = total, taxes, total-taxes, ready && open
	if len(opts) > 0 {
		data["Nights"] = opts[0].Nights
	}
	s.page(w, status, "rooms", data)
}

// arrivals are the times a guest can say they will come, on the hour.
var arrivals = func() []string {
	out := make([]string, 0, 18)
	for i := 6; i < 24; i++ {
		out = append(out, fmt.Sprintf("%02d:00", i))
	}
	return out
}()

// upTo is 0, 1, … n.
func upTo(n int) []int {
	out := make([]int, n+1)
	for i := range out {
		out[i] = i
	}
	return out
}

// roomsBill is how the total comes about: each kind of room night by night,
// and each tax by its name.
type roomsBill struct {
	Kinds []billKind
	Taxes []hotel.TaxLine
}

type billKind struct {
	Name   string
	Nights []hotel.NightPrice
	Varied bool // not the same price every night
}

func (s *Server) roomsBill(ctx context.Context, h *hotel.Hotel, picks []roomPick, in, out string) *roomsBill {
	var b roomsBill
	quotes, tax := map[int64]hotel.Quote{}, map[string]int{}
	for _, p := range picks {
		q, known := quotes[p.TypeID]
		if !known {
			var err error
			if q, err = h.QuoteStay(ctx, p.TypeID, in, out); err != nil {
				return nil // the total is still shown
			}
			quotes[p.TypeID] = q
			k := billKind{Name: p.Room.Name, Nights: q.Nights}
			for _, n := range q.Nights {
				k.Varied = k.Varied || n.RateKobo != q.Nights[0].RateKobo
			}
			b.Kinds = append(b.Kinds, k)
		}
		for _, l := range q.Taxes {
			i, seen := tax[l.Name]
			if !seen {
				i = len(b.Taxes)
				tax[l.Name] = i
				b.Taxes = append(b.Taxes, hotel.TaxLine{Name: l.Name, RateBP: l.RateBP})
			}
			b.Taxes[i].AmountKobo += l.AmountKobo
		}
	}
	return &b
}

// chooseRooms prices the rooms and says what is wrong with any that can't be
// booked. A room with no type yet gets the cheapest free one that fits.
func chooseRooms(picks []roomPick, opts []hotel.TypeAvailability) (total, taxes int64, ready bool) {
	left := map[int64]int{}
	byID := map[int64]*hotel.TypeAvailability{}
	for i := range opts {
		left[opts[i].ID], byID[opts[i].ID] = opts[i].Free, &opts[i]
	}
	for _, p := range picks {
		if p.TypeID != 0 {
			left[p.TypeID]--
		}
	}
	ready = len(picks) > 1 && len(opts) > 0
	seen := map[int64]int{}
	for i := range picks {
		p := &picks[i]
		if p.TypeID == 0 {
			var fits *hotel.TypeAvailability
			for j := range opts {
				o := &opts[j]
				if o.Capacity >= p.Adults+p.Children && left[o.ID] > 0 && (fits == nil || o.GrandKobo < fits.GrandKobo) {
					fits = o
				}
			}
			if fits == nil {
				p.Problem, ready = "No free room for these guests on these dates.", false
				continue
			}
			p.TypeID = fits.ID
			left[fits.ID]--
		}
		p.Room = byID[p.TypeID]
		if p.Room == nil {
			p.Problem, ready = "Choose another kind of room.", false
			continue
		}
		seen[p.TypeID]++
		switch {
		case p.Adults+p.Children > p.Room.Capacity:
			p.Problem = fmt.Sprintf("Too small: it sleeps %d. Choose a larger room or move a guest.", p.Room.Capacity)
		case p.Room.Free == 0:
			p.Problem = "Sold out for these dates. Choose another kind of room."
		case seen[p.TypeID] > p.Room.Free:
			p.Problem = fmt.Sprintf("Only %d left of this kind. Choose another kind for this room.", p.Room.Free)
		}
		if p.Problem != "" {
			ready = false
		}
		total += p.Room.GrandKobo
		taxes += p.Room.TaxKobo
	}
	return total, taxes, ready
}

func (s *Server) bookRooms(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	parseErr := r.ParseForm()
	again := func(msg string, status int) { s.roomsPage(w, r, t, prefix, msg, status) }
	fail := func(err error, what string) {
		msg := err.Error()
		if statusFor(err) == http.StatusInternalServerError {
			s.log.Error(what, "tenant", t.ID, "err", err)
			msg = "Something went wrong. Please contact the hotel before trying again."
		}
		again(msg, statusFor(err))
	}
	if !s.limiter.allow("book|" + t.Slug + "|" + s.clientIP(r)) {
		again("Too many booking attempts. Please wait a minute or call the hotel.", http.StatusTooManyRequests)
		return
	}
	f := r.PostForm
	picks, err := roomPicks(f, true)
	if err != nil {
		again(err.Error(), http.StatusBadRequest)
		return
	}
	quoted, qerr := strconv.ParseInt(f.Get("quoted_kobo"), 10, 64)
	method := f.Get("pay")
	if parseErr != nil || qerr != nil || quoted < 0 || len(f["quoted_kobo"]) != 1 || len(f["pay"]) != 1 || (method != "hotel" && method != "online") {
		again("Please check your details and choose a payment method.", http.StatusBadRequest)
		return
	}
	req := hotel.HoldRoomsRequest{Arrival: f.Get("arrival"), Request: f.Get("request"), RequestID: f.Get("request_id"), CheckIn: f.Get("check_in"), CheckOut: f.Get("check_out"), QuotedKobo: &quoted,
		Guest: hotel.Guest{Name: f.Get("name"), Phone: f.Get("phone"), Email: f.Get("email")}}
	for _, p := range picks {
		req.Rooms = append(req.Rooms, hotel.RoomWanted{RoomTypeID: p.TypeID, Adults: p.Adults, Children: p.Children, Guest: p.Guest})
	}
	if method == "online" {
		if !s.payOnline(t) {
			again("Online payment is no longer available. No booking was made. Choose another payment method or try again later.", http.StatusConflict)
			return
		}
		if err := canPayOnline(req.Guest); err != nil {
			fail(err, "online checkout")
			return
		}
	}
	b, err := s.holdRooms(r.Context(), t, req)
	if err != nil {
		fail(err, "booking rooms")
		return
	}
	if method == "online" {
		if b.Status != "hold" || b.PaymentRef != "" || len(b.Rooms) != len(req.Rooms) {
			err = checkoutStarted()
		} else {
			var to string
			if to, err = s.checkout(r.Context(), t, b, req.Guest, s.HotelURL(t.Slug)+"pay/return"); err == nil {
				http.Redirect(w, r, to, http.StatusSeeOther)
				return
			}
		}
		fail(err, "online checkout")
		return
	}
	if b, err = s.confirmAtHotel(r.Context(), t, b); err != nil {
		fail(err, "booking rooms")
		return
	}
	s.alertKind(t, "booking", bookingAlert(b, false))
	s.tellGuest(t, b, "confirmed")
	s.bookedPage(w, r, t, prefix, b, false)
}

// holdRooms is holdRoom for several rooms: the hotel's own system decides.
func (s *Server) holdRooms(ctx context.Context, t Tenant, req hotel.HoldRoomsRequest) (hotel.Booking, error) {
	if err := s.mayHold(t); err != nil {
		return hotel.Booking{}, err
	}
	if t.Mode == "cloud" {
		h, err := s.hotelDB(t)
		if err != nil {
			return hotel.Booking{}, err
		}
		return h.HoldRooms(ctx, req, s.cfg.HoldTTL)
	}
	var b hotel.Booking
	err := s.hub.Call(ctx, t.ID, link.MethodHoldRooms, req, &b, s.cfg.RPCTimeout)
	if err != nil && strings.Contains(err.Error(), "unknown method") {
		return hotel.Booking{}, bad("This hotel's system needs an update before it can take several rooms in one booking. No room was booked. Please book one room at a time or call the hotel.")
	}
	return b, err
}
