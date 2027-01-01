package cloud

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/guide"
	"hms/internal/hotel"
	"hms/internal/link"
	"hms/internal/qr"
)

//go:embed templates/*.html
var templatesFS embed.FS

// stars is a review's rating drawn as ★★★★☆ for 4 out of 5 (T124).
func stars(n int) string {
	n = min(max(n, 0), 5)
	return strings.Repeat("★", n) + strings.Repeat("☆", 5-n)
}

// Use only our embedded stylesheet as trusted CSS, never hotel input.
var hotelStyle = func() template.CSS {
	css, err := platform.ReadFile("platform_web/hotel.css")
	if err != nil {
		panic(err)
	}
	return template.CSS(css)
}()

func parseTemplates() *template.Template {
	all := template.Must(template.New("").Funcs(template.FuncMap{
		"asset": asset,
		"icon":  pageIcon,
		"bookingQR": func(ref string) template.HTML {
			// The encoder emits numeric coordinates only.
			svg, _ := qr.SVG(ref)
			return template.HTML(svg)
		},
		"naira":   Naira,
		"date":    prettyDate,
		"when":    lagosTime,
		"night":   shortDay,
		"pct":     func(bp int) string { return strconv.FormatFloat(float64(bp)/100, 'f', -1, 64) + "%" },
		"meta":    func(title string) pageMeta { return pageMeta{Title: title} },
		"brand":   Brand,
		"private": func(title string) pageMeta { return pageMeta{Title: title, NoIndex: true} },
		"inc":     func(i int) int { return i + 1 },
		"dec":     func(i int) int { return i - 1 },
		// T63: a room type's bed and features in words
		"bed":      func(code string) string { return hotel.LabelOf(hotel.BedTypes, code) },
		"feature":  func(code string) string { return hotel.LabelOf(hotel.RoomFeatures, code) },
		"slidekey": func(p Photo) string { return slideKey("p", p) },
		"stars":    stars,
		"reviewIn": func(v stayReview, base string) map[string]any { return map[string]any{"Review": v, "Base": base} },
	}).ParseFS(templatesFS, "templates/*.html"))
	// The hotel's page without its indentation: 3 KB less on every visit (T239).
	src, err := templatesFS.ReadFile("templates/hotel.html")
	if err != nil {
		panic(err)
	}
	return template.Must(all.New("hotel.html").Parse(string(indentation.ReplaceAll(src, []byte("\n")))))
}

var indentation = regexp.MustCompile(`\n\s+`)

// Naira formats kobo as ₦12,345 (or ₦12,345.50).
func Naira(kobo int64) string {
	neg := kobo < 0
	if neg {
		kobo = -kobo
	}
	whole := strconv.FormatInt(kobo/100, 10)
	var b strings.Builder
	for i, ch := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	out := "₦" + b.String()
	if k := kobo % 100; k != 0 {
		out += "." + strconv.FormatInt(100+k, 10)[1:]
	}
	if neg {
		out = "-" + out
	}
	return out
}

func prettyDate(s string) string {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return s
	}
	return t.Format("Mon 2 Jan 2006")
}

func (s *Server) page(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := s.tmpl.ExecuteTemplate(w, name+".html", data); err != nil {
		s.log.Error("template", "name", name, "err", err)
	}
}

// ---- platform pages ----

func (s *Server) signupDone(w http.ResponseWriter, r *http.Request, t Tenant, in draft) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	data := map[string]any{"Tenant": t, "URL": s.HotelURL(t.Slug), "PublicURL": s.cfg.PublicURL,
		"OwnerURL": s.cfg.PublicURL + "/owner/"}
	if t.Mode == "cloud" {
		// Cloud-only hotels use the staff app on the VPS; the owner's
		// password starts as the first admin's password.
		if _, err := h.CreateInitialAdmin(r.Context(), in.Owner, in.Hash); err != nil {
			s.writeErr(w, err)
			return
		}
		data["StaffURL"] = s.HotelURL(t.Slug) + "staff/"
	}
	if t.Mode == "edge" {
		code, err := s.control.NewPairingCode(r.Context(), t.ID, 24*time.Hour)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		data["Code"], data["Setup"], data["Windows"] = code, s.setupState(), onWindows(r)
	}
	data["Title"] = t.Name
	data["Path"] = "/signup"
	s.alerts.put(ownerNote{chat: s.bot().chat, dedupe: "signup|" + t.Slug, text: Brand() + " · New hotel registered: " + t.Slug})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	if e := platformPages.ExecuteTemplate(w, "complete.html", data); e != nil {
		s.log.Error("completion page", "err", e)
	}
}

// ---- a hotel's public pages ----

func (s *Server) serveHotel(w http.ResponseWriter, r *http.Request, t Tenant, prefix, path string) {
	switch {
	case path == "/staff":
		http.Redirect(w, r, prefix+"/staff/", http.StatusFound)
	case strings.HasPrefix(path, "/staff/"):
		if t.Mode != "cloud" {
			s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Staff app is at the hotel",
				"Text": "This hotel runs its own server. Open the staff app on the hotel network."})
			return
		}
		api, err := s.staffAPI(t)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		http.StripPrefix(prefix+"/staff", api).ServeHTTP(w, r)
		if r.Method == "POST" && (strings.HasSuffix(r.URL.Path, "/rooms") || strings.HasSuffix(r.URL.Path, "/room-types")) {
			s.markListing(t.ID)
		}
	case path == "/" && r.Method == http.MethodGet:
		s.hotelPage(w, r, t, prefix, "", http.StatusOK)
	case path == "/reviews" && r.Method == http.MethodGet: // T189
		s.allReviews(w, r, t, prefix)
	case path == "/questions" && r.Method == http.MethodGet: // T194
		s.hotelQuestions(w, r, t, prefix)
	case path == "/reviews/report" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.reportReview(w, r, t, prefix)
	case path == "/book" && r.Method == http.MethodPost:
		s.bookForm(w, r, t, prefix)
	case path == "/rooms" && r.Method == http.MethodGet: // T160: several rooms at once
		s.roomsPage(w, r, t, prefix, "", http.StatusOK)
	case path == "/rooms/book" && r.Method == http.MethodPost:
		s.bookRooms(w, r, t, prefix)
	case path == "/logo" && r.Method == http.MethodGet:
		s.hotelLogo(w, r, t)
	case path == "/login" && r.Method == http.MethodGet:
		s.hotelLoginPage(w, r, t, prefix)
	case strings.HasPrefix(path, "/v/R-") && r.Method == http.MethodGet:
		s.verifyStaffReceipt(w, r, t, strings.TrimPrefix(path, "/v/"))
	case strings.HasPrefix(path, "/v/") && r.Method == http.MethodGet: // T132: is this printed register genuine?
		s.verifyPrint(w, r, t, prefix, strings.TrimPrefix(path, "/v/"))
	case path == "/indexnow-"+s.indexNowKey()+".txt" && r.Method == http.MethodGet:
		// IndexNow checks the key on the address it is told about (T136).
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, s.indexNowKey())
	case path == "/robots.txt" && r.Method == http.MethodGet:
		// A hotel's own address is open to search engines; the site map at
		// ghms.ng lists its page (T136).
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "User-agent: *\nAllow: /\nSitemap: "+s.cfg.PublicURL+"/sitemap.xml")
	case path == "/signup" || strings.HasPrefix(path, "/signup/"):
		// T130: the sign-up and the owner's password reset are the
		// platform's, also when a link was followed at a hotel's address.
		to := s.cfg.PublicURL + path
		if r.URL.RawQuery != "" {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, http.StatusFound)
	case strings.HasPrefix(path, "/media/") && r.Method == http.MethodGet:
		s.serveMedia(w, r, t, strings.TrimPrefix(path, "/media/"))
	case path == "/pay/return" && r.Method == http.MethodGet:
		s.payReturn(w, r, t, prefix)
	case path == "/d" && (r.Method == http.MethodGet || r.Method == http.MethodPost): // T73: the front desk QR card
		s.deskPage(w, r, t, prefix)
	case path == "/desk-card" && r.Method == http.MethodGet:
		s.deskCard(w, r, t, prefix)
	case strings.HasPrefix(path, "/receipt/") && r.Method == http.MethodGet:
		s.receiptPage(w, r, strings.TrimPrefix(path, "/receipt/"), false)
	case strings.HasPrefix(path, "/pay/transfer/") && strings.HasSuffix(path, "/cancel") && r.Method == http.MethodPost:
		s.cancelTransfer(w, r, t, prefix, strings.TrimSuffix(strings.TrimPrefix(path, "/pay/transfer/"), "/cancel"))
	case strings.HasPrefix(path, "/pay/transfer/") && r.Method == http.MethodGet: // T73
		s.transferPage(w, r, t, prefix, strings.TrimPrefix(path, "/pay/transfer/"))
	case path == "/api/availability" && r.Method == http.MethodGet:
		s.apiAvailability(w, r, t)
	case path == "/api/book" && r.Method == http.MethodPost:
		s.apiBook(w, r, t)
	default:
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Page not found", "Text": "That page does not exist."})
	}
}

// bookingOpen says whether this hotel can take an online booking right now.
func (s *Server) bookingOpen(t Tenant) (bool, string) {
	switch {
	case t.Suspended || billingSuspended(t):
		// Set by the platform admin. Bookings already being paid for are
		// still confirmed (deliver does not check this); only new ones stop.
		return false, "Online booking is not available for this hotel at the moment."
	case t.OwnershipHold != "": // T77
		return false, "Online booking opens once the hotel's ownership has been checked."
	case !t.BookingEnabled:
		return false, "The hotel has switched online booking off for now."
	case t.Mode == "edge" && !s.hub.Online(t.ID):
		return false, "Online booking is paused because the hotel's system is offline."
	}
	return true, ""
}

// Earlier booking forms did not send guest counts.
func party(r *http.Request) (int, int, bool) {
	adults, children := 1, 0
	if v := r.FormValue("adults"); v != "" {
		adults, _ = strconv.Atoi(v)
	}
	if v := r.FormValue("children"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return 1, 0, false
		}
		children = n
	}
	if adults < 1 || adults > 20 || children < 0 || children > 20 || len(r.Form["adults"]) > 1 || len(r.Form["children"]) > 1 {
		return 1, 0, false
	}
	return adults, children, true
}

// nextStay fills in or mends the dates asked for: tonight, for one night.
func nextStay(h *hotel.Hotel, in, out string) (string, string) {
	if in == "" || in < h.Today() { // a link shared on an earlier day starts today
		in = h.Today()
	}
	if out == "" || out <= in {
		if d, err := time.Parse("2006-01-02", in); err == nil {
			out = d.AddDate(0, 0, 1).Format("2006-01-02")
		}
	}
	return in, out
}

func (s *Server) hotelPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix, errMsg string, status int) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	in, out := nextStay(h, r.FormValue("check_in"), r.FormValue("check_out"))
	open, why := s.bookingOpen(t)
	if !open && t.Mode == "edge" && t.BookingEnabled && !s.edgePaired(r.Context(), t.ID) {
		// The hotel's own computer isn't set up yet: nothing is "offline",
		// online booking just hasn't started.
		why = "Online booking opens soon."
	}
	adults, children, valid := party(r)
	if !valid && errMsg == "" {
		errMsg = "Choose 1 to 20 adults and 0 to 20 children."
	}
	c := s.contactFor(r.Context(), t)
	content, meta := s.publicContent(r.Context(), t, c)
	data := map[string]any{
		"Tenant": t, "Base": prefix + "/", "Open": open, "ClosedReason": why, "Contact": c,
		"Page": content, "Meta": meta,
		"Adults": adults, "Children": children, "Party": adults + children,
		"Selected": r.PostFormValue("room_type_id"),
		"CheckIn":  in, "CheckOut": out, "Today": h.Today(), "Error": errMsg,
		"RequestID": auth.RandomToken(12), "Form": r.PostForm, "PayOnline": s.payOnline(t),
	}
	if rules, e := h.CancelRules(r.Context()); e == nil {
		data["Cancel"] = rules
	}
	if a, err := s.transferAccount(r.Context(), t.ID); err == nil && a.ready() { // T73
		data["PayTransfer"] = true
	}
	// Availability shown here comes from the VPS copy and may be a few seconds
	// old. The hotel's own server makes the final check when the guest books.
	opts, err := h.Availability(r.Context(), in, out, true)
	if err != nil {
		if data["Error"] == "" {
			data["Error"] = err.Error()
		}
	} else {
		data["Options"] = opts
		var cheapest int64
		for _, o := range opts {
			if o.Free > 0 && o.Capacity >= adults+children && (cheapest == 0 || o.GrandKobo < cheapest) {
				cheapest = o.GrandKobo
			}
		}
		data["FromTotal"] = cheapest
		if open {
			fitting := make([]hotel.TypeAvailability, 0, len(opts))
			for _, o := range opts {
				if o.Capacity >= adults+children {
					fitting = append(fitting, o)
				}
			}
			s.whenFree(r.Context(), h, t, data, fitting, in) // T126
		}
		if len(opts) > 0 {
			data["Nights"] = opts[0].Nights
		}
		free, largest := 0, 0 // T160: several rooms at once
		for _, o := range opts {
			free += o.Free
			if o.Free > 0 {
				largest = max(largest, o.Capacity)
			}
		}
		if open && free > 1 {
			data["RoomsURL"] = roomsLink(prefix+"/", in, out, nil)
			asked, _ := strconv.Atoi(r.FormValue("rooms")) // from a search for several (T162)
			tooMany := adults+children > largest
			if asked > 1 || tooMany {
				data["TooMany"] = tooMany
				if picks := splitParty(adults, children, largest, asked); len(picks) > 0 && len(picks) <= free {
					data["SplitRooms"], data["RoomsURL"] = len(picks), roomsLink(prefix+"/", in, out, picks)
				} else if tooMany {
					delete(data, "RoomsURL")
				}
			}
		}
		rooms := make([]galleryRoom, len(opts))
		for i, o := range opts {
			rooms[i] = galleryRoom{ID: o.ID, Name: o.Name, Rate: o.AvgNightKobo}
		}
		data["Gallery"] = hotelGallery(prefix+"/", t.Name, content.HotelPhotos, rooms, content.RoomPhotos) // T67; nil without photos
	}
	// Preserve the whole stay for recovery links, including group size.
	// Never tell guests to switch hotels when the current one fits.
	q := r.URL.Query()
	q.Set("check_in", in)
	q.Set("check_out", out)
	q.Set("adults", strconv.Itoa(adults))
	q.Set("children", strconv.Itoa(children))
	if wanted, ok := s.stayWanted(q); ok && valid && err == nil {
		data["RequestedRooms"] = wanted.Rooms
		_, data["RequestedFacilities"] = guide.Wanted(q["has"])
		suitable := false
		for _, o := range opts {
			if o.Free > 0 && o.Capacity >= adults+children {
				suitable = true
				break
			}
		}
		if !open || !suitable || wanted.Rooms > 1 {
			data["Recovery"] = s.recoverStay(t.ID, wanted, q["has"], open)
		}
	}
	if g, _ := data["Gallery"].(*gallery); g == nil && len(content.HotelPhotos) > 0 { // no rooms to show: the hotel's own photos still do
		data["Gallery"] = hotelGallery(prefix+"/", t.Name, content.HotelPhotos, nil, nil)
	}
	// Small pages can show the room picker without another network trip.
	// Larger galleries and room lists need the HTML budget for their content.
	g, _ := data["Gallery"].(*gallery)
	if len(opts) <= 4 && (g == nil || g.Total <= 5) {
		data["HotelStyle"] = hotelStyle
	}
	if r.Method == "GET" && r.URL.Query().Get("from") == "directory" {
		s.countTap(t.ID, "booking page")
	}
	reviews, reviewErr := s.readReviews(r.Context(), t.ID, 5)
	data["Reviews"], data["ReviewsLoaded"] = reviews, reviewErr == nil
	if len(reviews) > 0 {
		data["Spread"], _ = s.reviewSpread(r.Context(), t.ID) // T189
	}
	data["Rating"] = s.ratingLine(r.Context(), t.ID)
	if facts, e := s.facts(r.Context(), t.ID); e == nil { // T194: only what the hotel has answered
		var known []fact
		var feats []map[string]any
		for _, f := range facts {
			if f.Known() {
				known = append(known, f)
				feats = append(feats, map[string]any{"@type": "LocationFeatureSpecification", "name": f.Name, "value": f.Answer == "yes" || f.Answer == "paid" && f.Code != "breakfast"})
			}
		}
		if data["Known"] = known; len(known) > 0 { // search engines read what the page shows
			old, _ := meta.LD["amenityFeature"].([]map[string]any)
			meta.LD["amenityFeature"] = append(old, feats...)
		}
	}
	data["Announcements"] = s.showingAnnouncements(r.Context(), t.ID) // T66
	var lat, lng float64
	var address string
	s.control.db.QueryRowContext(r.Context(), `SELECT coalesce(nullif(address,''),area) FROM tenants WHERE id=?`, t.ID).Scan(&address)
	if s.control.db.QueryRowContext(r.Context(), `SELECT lat_e6,lng_e6 FROM tenants WHERE id=?`, t.ID).Scan(&lat, &lng) == nil {
		data["Directions"] = fmt.Sprintf("https://www.google.com/maps/dir/?api=1&destination=%f,%f", lat/1e6, lng/1e6)
	}
	data["Share"] = shareHotel(t.Name, strings.Trim(address+", "+t.City, ", "), lat/1e6, lng/1e6, s.HotelURL(t.Slug))
	s.page(w, status, "hotel", data)
}

// whenFree adds, for dates that are sold out, the first day each room type
// is free again and the links to be told on Telegram (T126).
func (s *Server) whenFree(ctx context.Context, h *hotel.Hotel, t Tenant, data map[string]any, opts []hotel.TypeAvailability, in string) {
	if len(opts) == 0 {
		return
	}
	soon, soonOut, wait := map[int64]string{}, map[int64]string{}, map[int64]string{}
	full, earliest := true, ""
	for _, o := range opts {
		if o.Free > 0 {
			full = false
			continue
		}
		if d, err := h.NextFree(ctx, o.ID, in, o.Nights, 60); err == nil && d != "" {
			soon[o.ID] = d
			if x, err := time.Parse("2006-01-02", d); err == nil {
				soonOut[o.ID] = x.AddDate(0, 0, o.Nights).Format("2006-01-02")
			}
			if earliest == "" || d < earliest {
				earliest = d
			}
		}
		wait[o.ID] = s.waitLink(t.ID, o.ID, in, o.Nights)
	}
	data["Soon"], data["SoonOut"], data["Wait"] = soon, soonOut, wait
	if full {
		data["AllFull"] = true
		data["Earliest"] = earliest
		data["WaitAny"] = s.waitLink(t.ID, 0, in, opts[0].Nights)
		if earliest != "" {
			if d, err := time.Parse("2006-01-02", earliest); err == nil {
				data["EarliestOut"] = d.AddDate(0, 0, opts[0].Nights).Format("2006-01-02")
			}
		}
	}
}

// edgePaired says whether a hotel's own computer was ever set up.
func (s *Server) edgePaired(ctx context.Context, id int64) bool {
	var yes bool
	s.control.db.QueryRowContext(ctx, `SELECT exists(SELECT 1 FROM edge_devices WHERE tenant_id=?)`, id).Scan(&yes)
	return yes
}

// mayHold is bookingOpen as an error, for a booking being made.
func (s *Server) mayHold(t Tenant) error {
	if open, _ := s.bookingOpen(t); open {
		return nil
	}
	if !t.BookingEnabled || t.Suspended || t.OwnershipHold != "" || billingSuspended(t) {
		return hotel.ErrClosed
	}
	return ErrOffline
}

// holdRoom asks the hotel's source of truth to hold a room. For hotels with
// their own server the VPS never decides: the hotel server does.
func (s *Server) holdRoom(ctx context.Context, t Tenant, req hotel.HoldRequest) (hotel.Booking, error) {
	if err := s.mayHold(t); err != nil {
		return hotel.Booking{}, err
	}
	if t.Mode == "cloud" {
		h, err := s.hotelDB(t)
		if err != nil {
			return hotel.Booking{}, err
		}
		return h.Hold(ctx, req, s.cfg.HoldTTL)
	}
	var b hotel.Booking
	method := link.MethodHold
	if req.Adults > 1 || req.Children != 0 {
		method = link.MethodHoldParty
	}
	err := s.hub.Call(ctx, t.ID, method, req, &b, s.cfg.RPCTimeout)
	if method == link.MethodHoldParty && err != nil && strings.Contains(err.Error(), "unknown method") {
		return hotel.Booking{}, bad("This hotel needs an update to book for more than one guest online. Please contact the hotel.")
	}
	return b, err
}

// placeBooking makes a pay-at-hotel booking: hold, then confirm at once.
func (s *Server) placeBooking(ctx context.Context, t Tenant, req hotel.HoldRequest) (hotel.Booking, error) {
	b, err := s.holdRoom(ctx, t, req)
	if err != nil {
		return b, err
	}
	return s.confirmAtHotel(ctx, t, b)
}

// confirmAtHotel confirms a held booking the guest pays for on arrival.
func (s *Server) confirmAtHotel(ctx context.Context, t Tenant, b hotel.Booking) (hotel.Booking, error) {
	if t.Mode == "cloud" {
		h, err := s.hotelDB(t)
		if err != nil {
			return b, err
		}
		b, err = h.Confirm(ctx, b.Ref, "pay_at_hotel", 0)
		if err == nil {
			s.recordTestBooking(t.ID)
		}
		return b, err
	}
	err := s.hub.Call(ctx, t.ID, link.MethodConfirm, link.ConfirmParams{Ref: b.Ref, PaymentRef: "pay_at_hotel"}, &b, s.cfg.RPCTimeout)
	if err == nil {
		s.recordTestBooking(t.ID)
	}
	return b, err
}

func (s *Server) bookForm(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	parseErr := r.ParseForm()
	if !s.limiter.allow("book|" + t.Slug + "|" + s.network(r)) {
		s.hotelPage(w, r, t, prefix, "Too many booking attempts. Please wait a minute or call the hotel.", http.StatusTooManyRequests)
		return
	}
	adults, children, ok := party(r)
	if !ok {
		s.hotelPage(w, r, t, prefix, "Choose 1 to 20 adults and 0 to 20 children.", 400)
		return
	}
	typeID, _ := strconv.ParseInt(r.FormValue("room_type_id"), 10, 64)
	req := hotel.HoldRequest{
		Adults: adults, Children: children,
		RequestID:  r.FormValue("request_id"),
		RoomTypeID: typeID,
		CheckIn:    r.FormValue("check_in"),
		CheckOut:   r.FormValue("check_out"),
		Guest:      hotel.Guest{Name: r.FormValue("name"), Phone: r.FormValue("phone"), Email: r.FormValue("email")},
	}
	if req.RequestID == "" {
		req.RequestID = auth.RandomToken(12)
	}
	if r.Form.Has("quoted_kobo") {
		total, err := strconv.ParseInt(r.FormValue("quoted_kobo"), 10, 64)
		if err != nil || total < 0 || len(r.Form["quoted_kobo"]) != 1 {
			s.hotelPage(w, r, t, prefix, "Check the room price and try again.", 400)
			return
		}
		req.QuotedKobo = &total
	}
	// Older hotel-only pages have no pay field. Never treat a malformed
	// form or an explicit choice as that legacy default.
	method := r.FormValue("pay")
	if parseErr != nil || len(r.Form["pay"]) > 1 || (r.Form.Has("pay") && method != "hotel" && method != "online" && method != "transfer") {
		s.hotelPage(w, r, t, prefix, "Please check your details and choose a payment method.", http.StatusBadRequest)
		return
	}
	if method == "online" {
		if !s.payOnline(t) {
			s.hotelPage(w, r, t, prefix, "Online payment is no longer available. No booking was made. Choose another payment method or try again later.", http.StatusConflict)
			return
		}
		url, err := s.startPayment(r.Context(), t, req, s.HotelURL(t.Slug)+"pay/return")
		if err != nil {
			msg := err.Error()
			if statusFor(err) == http.StatusInternalServerError {
				s.log.Error("online checkout", "tenant", t.ID)
				msg = "We could not start checkout. Please contact the hotel before trying again."
			}
			s.hotelPage(w, r, t, prefix, msg, statusFor(err))
			return
		}
		http.Redirect(w, r, url, http.StatusSeeOther)
		return
	}
	if method == "transfer" { // T73
		x, err := s.startTransfer(r.Context(), t, req)
		if err != nil {
			msg := err.Error()
			if statusFor(err) == http.StatusInternalServerError {
				s.log.Error("transfer booking", "tenant", t.ID, "err", err)
				msg = "Something went wrong. Please try again or call the hotel."
			}
			s.hotelPage(w, r, t, prefix, msg, statusFor(err))
			return
		}
		http.Redirect(w, r, prefix+"/pay/transfer/"+x.Token, http.StatusSeeOther)
		return
	}
	b, err := s.placeBooking(r.Context(), t, req)
	if err != nil {
		msg := err.Error()
		if statusFor(err) == http.StatusInternalServerError {
			s.log.Error("booking", "tenant", t.ID, "err", err)
			msg = "Something went wrong. Please try again or call the hotel."
		}
		s.hotelPage(w, r, t, prefix, msg, statusFor(err))
		return
	}
	s.alertKind(t, "booking", bookingAlert(b, false))
	s.tellGuest(t, b, "confirmed")
	s.bookedPage(w, r, t, prefix, b, false)
}

func (s *Server) apiAvailability(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	opts, err := h.Availability(r.Context(), r.URL.Query().Get("check_in"), r.URL.Query().Get("check_out"), true)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	open, why := s.bookingOpen(t)
	writeJSON(w, http.StatusOK, map[string]any{"booking_open": open, "closed_reason": why, "options": opts})
}

func (s *Server) apiBook(w http.ResponseWriter, r *http.Request, t Tenant) {
	if !s.limiter.allow("book|" + t.Slug + "|" + s.network(r)) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"code": "rate_limited", "error": "too many attempts"})
		return
	}
	var req hotel.HoldRequest
	if err := readJSON(w, r, &req, 32<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if req.RequestID == "" {
		req.RequestID = auth.RandomToken(12)
	}
	req.TransferMinutes = 0 // only the booking form may hold a room for a transfer
	b, err := s.placeBooking(r.Context(), t, req)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.alertKind(t, "booking", bookingAlert(b, false))
	s.tellGuest(t, b, "confirmed")
	writeJSON(w, http.StatusOK, b)
}

// hotelContact is how guests reach a hotel: its profile (T25), falling back
// to what the owner gave at sign-up.
type hotelContact struct {
	Address, Phone, Email, Website string
	Area, City, State              string // where it is, for the banner (T124)
	CheckInTime, CheckoutTime      string
	HasLogo                        bool
}

// PhoneLink is the phone number for a tel: link: digits, with a leading +.
func (c hotelContact) PhoneLink() string {
	var b strings.Builder
	for i, r := range c.Phone {
		if (r >= '0' && r <= '9') || (r == '+' && i == 0) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// contactFor reads the hotel profile from the hotel's database (the VPS copy
// for hotels with their own PC). Any error falls back to the sign-up details.
func (s *Server) contactFor(ctx context.Context, t Tenant) hotelContact {
	c := hotelContact{Phone: t.Phone, City: t.City}
	var address string // from sign-up, when the hotel's profile has none (T124)
	s.control.db.QueryRowContext(ctx, `SELECT address,area,state FROM tenants WHERE id=?`, t.ID).Scan(&address, &c.Area, &c.State)
	if c.Area == c.City {
		c.Area = ""
	}
	c.Address = strings.Trim(strings.Join([]string{address, c.Area, t.City}, ", "), ", ")
	for strings.Contains(c.Address, ", ,") {
		c.Address = strings.ReplaceAll(c.Address, ", ,", ",")
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return c
	}
	p, err := h.GetProfile(ctx)
	if err != nil {
		return c
	}
	if p.Address != "" {
		c.Address = p.Address
	}
	if p.Phone != "" {
		c.Phone = p.Phone
	}
	c.Email, c.Website, c.HasLogo = p.Email, p.Website, p.Logo != ""
	c.CheckInTime, c.CheckoutTime = p.Checkout.CheckInTime, p.Checkout.CheckoutTime
	return c
}

// hotelLogo serves the logo saved in the hotel profile.
func (s *Server) hotelLogo(w http.ResponseWriter, r *http.Request, t Tenant) {
	h, err := s.hotelDB(t)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	mime, data, err := h.LogoImage(r.Context())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Write(data)
}

// hotelLoginPage is a hotel's own login page (T65), at
// firsthotel.ghms.ng/login: the owner's login, and the staff login for a
// hotel with no hotel PC (the others sign in on the hotel computer).
func (s *Server) hotelLoginPage(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	data := map[string]any{"Title": "Sign in · " + t.Name, "Hotel": t.Name, "Page": prefix + "/", "Logo": "", "StaffURL": ""}
	if t.Mode == "cloud" {
		data["StaffURL"] = prefix + "/staff/"
	}
	if h, err := s.hotelDB(t); err == nil {
		if _, logo, err := h.LogoImage(r.Context()); err == nil && len(logo) > 0 {
			data["Logo"] = prefix + "/logo"
		}
	}
	s.page(w, http.StatusOK, "login", data)
}

// ratingLine is the banner's "4.7 · 12 reviews": the average of every guest
// review still shown. A hotel with fewer than three shows none, so one
// review can't stand for the hotel (T124).
func (s *Server) ratingLine(ctx context.Context, tenantID int64) string {
	var stars, many int
	if s.control.db.QueryRowContext(ctx, `SELECT coalesce(sum(rating),0),count(*) FROM stay_reviews WHERE tenant_id=? AND removed=0 AND rating IS NOT NULL`, tenantID).Scan(&stars, &many) != nil || many < enoughReviews {
		return ""
	}
	return fmt.Sprintf("%s · %d reviews", oneDecimal(tenths(stars, many)), many) // the same figure as beside the reviews
}
