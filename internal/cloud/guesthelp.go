package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"hms/internal/hotel"
)

// Help with a booking (T188). The guest writes from their private booking
// page (/r/<token>/help); the hotel answers from the owner dashboard. If the
// hotel hasn't answered in time, the guest can ask ghms.ng support to look
// too, and only then can support read it.
//
// A request records words. It never cancels, changes, charges or refunds:
// what the bill says is read from the hotel's own records each time it is
// shown. Asking to cancel has its own button (T84).

// helpAbout is what a guest can ask about, in the order they see it.
var helpAbout = []struct {
	Key, Name string
	Soon      bool // can't wait a day when the stay is today
}{
	{"arrival", "Arriving, directions or check-in time", true},
	{"room", "A problem in my room or at the hotel", true},
	{"change", "Changing my dates, room or guests", false},
	{"payment", "A payment or my bill", false},
	{"refund", "A refund", false},
	{"access", "Disability or other special needs", false},
	{"other", "Something else", false},
}

const (
	helpWords     = 1000 // letters in one message
	helpOpenMost  = 3    // open requests on one booking
	helpAllMost   = 20   // requests on one booking, ever
	helpDayMost   = 20   // messages from one booking's guest in a day
	helpLogMost   = 200  // lines shown of one request, the newest
	helpDays      = 90   // after check-out a guest can still ask, this long
	helpReopen    = 14 * 24 * time.Hour
	helpSoon      = 2 * time.Hour
	helpUsual     = 24 * time.Hour
	helpPageSize  = 20
	helpDoneOrder = "r.updated_at DESC,r.id DESC"
)

func conflict(msg string) error { return &hotel.Error{Code: "conflict", Msg: msg} }

var errHelpChanged = conflict("someone answered while you had this open. Read the latest and try again")

type helpRequest struct {
	ID       int64  `json:"id"`
	Code     string `json:"code"`
	Ref      string `json:"ref"`
	About    string `json:"about"`
	Status   string `json:"status"`
	Platform bool   `json:"platform"`
	Rev      int64  `json:"rev"`
	Due      string `json:"due"`
	Late     bool   `json:"late"` // the hotel should have answered by now
	Created  string `json:"created_at"`
	Updated  string `json:"updated_at"`
	Taken    string `json:"taken_by"` // T193: who deals with it, for the hotel and support
	Urgent   bool   `json:"urgent"`

	tenant     int64
	told, seen string
}

type helpLine struct {
	ID      int64  `json:"id"`
	Who     string `json:"who"` // guest, hotel or ghms
	Did     string `json:"did"`
	Words   string `json:"words"`
	Private bool   `json:"private"`
	At      string `json:"at"`
	By      string `json:"by,omitempty"` // which of the hotel's staff (T190); for the hotel and support, not the guest
}

func (r helpRequest) AboutName() string {
	for _, a := range helpAbout {
		if a.Key == r.About {
			return a.Name
		}
	}
	return "Something else"
}

// Open says whether the guest can still write in it.
func (r helpRequest) Open() bool { return r.Status != "closed" }

const helpCols = `r.id,r.code,r.tenant_id,r.booking_ref,r.about,r.status,r.platform,r.rev,r.due_at,r.told_at,r.seen_at,r.created_at,r.updated_at,r.taken_by,r.urgent`

func (s *Server) scanHelp(row interface{ Scan(...any) error }) (r helpRequest, err error) {
	err = row.Scan(&r.ID, &r.Code, &r.tenant, &r.Ref, &r.About, &r.Status, &r.Platform, &r.Rev, &r.Due, &r.told, &r.seen, &r.Created, &r.Updated, &r.Taken, &r.Urgent)
	if errors.Is(err, sql.ErrNoRows) {
		return r, hotel.ErrNotFound
	}
	// Two weeks after it was sorted out it is closed, with nothing to run.
	if r.Status == "resolved" && r.Updated < stamp(s.now().Add(-helpReopen)) {
		r.Status = "closed"
	}
	r.Late = r.Due != "" && r.Due <= stamp(s.now())
	return r, err
}

func (s *Server) helpList(ctx context.Context, where string, args ...any) ([]helpRequest, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT `+helpCols+` FROM guest_help r WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []helpRequest{}
	for rows.Next() {
		r, err := s.scanHelp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// helpLog is what was said, the oldest first: the newest lines, or those
// before one when before isn't 0. Notes only when asked for.
func (s *Server) helpLog(ctx context.Context, id int64, notes bool, before int64) ([]helpLine, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT id,who,did,words,private,created_at,CASE WHEN ?1 AND who='hotel' THEN by_name ELSE '' END FROM (SELECT * FROM guest_help_log WHERE help_id=?2 AND (?1 OR private=0) AND (?4=0 OR id<?4) ORDER BY id DESC LIMIT ?3) ORDER BY id`, notes, id, helpLogMost, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []helpLine{}
	for rows.Next() {
		var l helpLine
		if err := rows.Scan(&l.ID, &l.Who, &l.Did, &l.Words, &l.Private, &l.At, &l.By); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// helpNext is every move there is: what a request becomes when who does do,
// or ok=false when that can't be done now.
func helpNext(status, who, do string, private bool) (next string, ok bool) {
	if private {
		return status, who != "guest" && (do == "note" || status != "closed") // a note also on a closed one
	}
	if status == "closed" {
		return "", false
	}
	switch who + " " + do {
	case "guest wrote": // answers, adds something, or opens a resolved one again
		return "waiting_hotel", true
	case "guest solved":
		return "closed", true
	case "guest ghms_asked":
		return status, status == "waiting_hotel" || status == "looking"
	case "hotel wrote", "ghms wrote":
		return "waiting_guest", true
	case "hotel looking", "ghms looking":
		return "looking", status == "waiting_hotel"
	case "hotel resolved", "ghms resolved":
		return "resolved", status != "resolved"
	}
	return "", false
}

// quietMoves are for the people answering: the guest never sees them, and
// they change neither whose turn it is nor the deadline (T193).
var quietMoves = map[string]bool{"note": true, "took": true, "gave_back": true, "urgent": true, "not_urgent": true}

// cleanHelp tidies what was written, keeping its lines, and takes out
// anything that is a card number: it must never be kept or shown to staff.
func cleanHelp(words string) (string, error) {
	words = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\r' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // also characters that turn text around
			return -1
		}
		return r
	}, strings.ToValidUTF8(words, "")))
	if len([]rune(words)) > helpWords {
		return "", bad("write up to %d letters", helpWords)
	}
	return hideCards(words), nil
}

var cardLike = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)

func hideCards(s string) string {
	return cardLike.ReplaceAllStringFunc(s, func(m string) string {
		sum, n := 0, 0
		for i := len(m) - 1; i >= 0; i-- { // Luhn, which every card number passes
			if m[i] < '0' || m[i] > '9' {
				continue
			}
			d := int(m[i] - '0')
			if n%2 == 1 {
				if d *= 2; d > 9 {
					d -= 9
				}
			}
			sum += d
			n++
		}
		if sum%10 != 0 {
			return m
		}
		return "[card number removed]"
	})
}

// helpDue is when the hotel should have answered. Not a promise that someone
// is there: it is when the guest may ask ghms.ng to look too.
func (s *Server) helpDue(about string, b hotel.Booking) string {
	wait := helpUsual
	today := lagosDate(s.now())
	for _, a := range helpAbout {
		if a.Key == about && a.Soon && b.CheckIn <= today && b.CheckOut >= today {
			wait = helpSoon
		}
	}
	return stamp(s.now().Add(wait))
}

// openHelp starts a request. The same form sent twice makes one.
func (s *Server) openHelp(ctx context.Context, rc receipt, about, words, once string) (string, error) {
	known := false
	for _, a := range helpAbout {
		known = known || a.Key == about
	}
	if !known {
		return "", bad("choose what you need help with")
	}
	words, err := cleanHelp(words)
	if err != nil {
		return "", err
	}
	if words == "" {
		return "", bad("write what you need, so the hotel can answer")
	}
	b, t, now := rc.Booking, rc.Tenant, stamp(s.now())
	if b.CheckOut < lagosDate(s.now().AddDate(0, 0, -helpDays)) {
		return "", bad("this stay ended more than %d days ago. Please call the hotel", helpDays)
	}
	if err := s.helpDay(ctx, t.ID, b.Ref); err != nil {
		return "", err
	}
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	code := "HR-" + shortToken()[:6]
	// The limits and the double tap are checked in the same step as the insert.
	res, err := tx.ExecContext(ctx, `INSERT INTO guest_help(code,tenant_id,booking_ref,about,status,due_at,seen_at,created_at,updated_at)
		SELECT ?1,?2,?3,?4,'waiting_hotel',?5,?6,?6,?6
		WHERE (SELECT count(*) FROM guest_help WHERE tenant_id=?2 AND booking_ref=?3 AND status NOT IN ('resolved','closed'))<?7
		 AND (SELECT count(*) FROM guest_help WHERE tenant_id=?2 AND booking_ref=?3)<?8
		 AND NOT EXISTS (SELECT 1 FROM guest_help r JOIN guest_help_log l ON l.help_id=r.id WHERE r.tenant_id=?2 AND r.booking_ref=?3 AND l.once=?9)`,
		code, t.ID, b.Ref, about, s.helpDue(about, b), now, helpOpenMost, helpAllMost, once)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		err := tx.QueryRowContext(ctx, `SELECT r.code FROM guest_help r JOIN guest_help_log l ON l.help_id=r.id WHERE r.tenant_id=? AND r.booking_ref=? AND l.once=?`, t.ID, b.Ref, once).Scan(&code)
		if err == nil {
			return code, nil // sent already
		}
		return "", bad("you already have open requests for this booking. Add to one of them, or call the hotel")
	}
	id, err := res.LastInsertId()
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO guest_help_log(help_id,who,did,words,once,created_at) VALUES(?,'guest','asked',?,?,?)`, id, words, once, now); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	s.tellHotelHelp(t, b, helpRequest{Code: code, About: about}, words)
	return code, nil
}

// helpDay stops one booking's link from being used to flood a hotel.
func (s *Server) helpDay(ctx context.Context, tenant int64, ref string) error {
	var n int
	if err := s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM guest_help r JOIN guest_help_log l ON l.help_id=r.id WHERE r.tenant_id=? AND r.booking_ref=? AND l.who='guest' AND l.created_at>?`,
		tenant, ref, stamp(s.now().AddDate(0, 0, -1))).Scan(&n); err != nil {
		return err
	}
	if n >= helpDayMost {
		return bad("that is a lot of messages for one day. Please call the hotel")
	}
	return nil
}

type helpMove struct {
	Rev   int64  `json:"rev"` // the change the screen showed; the guest's page sends none
	Do    string `json:"do"`
	Words string `json:"words"`
	Once  string `json:"once"`
	who   string
	by    string
}

// moveHelp makes one move, all of it or none: the new state, the line in the
// log and the message to the guest are one transaction. It says whether the
// guest is told by SMS or email.
func (s *Server) moveHelp(ctx context.Context, r helpRequest, m helpMove) (told bool, err error) {
	words, err := cleanHelp(m.Words)
	if err != nil {
		return false, err
	}
	private := quietMoves[m.Do]
	if private && m.Do != "note" {
		words = "" // nothing is hidden in a mark
	}
	if words == "" && (m.Do == "wrote" || m.Do == "note" || m.Do == "resolved") {
		return false, bad("write something first")
	}
	if len(m.Once) < 8 || len(m.Once) > 64 {
		return false, bad("this page is out of date. Open it again")
	}
	if m.who == "guest" {
		if err := s.helpDay(ctx, r.tenant, r.Ref); err != nil {
			return false, err
		}
	}
	t, err := s.control.TenantByID(ctx, r.tenant)
	if err != nil {
		return false, err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return false, err
	}
	b, err := h.Stay(ctx, r.Ref)
	if err != nil {
		return false, err
	}
	for try := 0; ; try++ {
		var sent bool
		if err := s.control.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM guest_help_log WHERE help_id=? AND once=?)`, r.ID, m.Once).Scan(&sent); err != nil {
			return false, err
		}
		if sent {
			return false, nil // the same tap again
		}
		if r, err = s.scanHelp(s.control.db.QueryRowContext(ctx, `SELECT `+helpCols+` FROM guest_help r WHERE r.id=?`, r.ID)); err != nil {
			return false, err
		}
		if m.who != "guest" && m.Rev != r.Rev {
			return false, errHelpChanged
		}
		next, ok := helpNext(r.Status, m.who, m.Do, private)
		if ok && m.Do == "ghms_asked" {
			ok = r.Late && !r.Platform
		}
		if !ok {
			if r.Status == "closed" {
				return false, bad("this request is closed. Start a new one if you still need help")
			}
			return false, bad("that can't be done with this request now")
		}
		// Whoever answers first is dealing with it, unless somebody already is.
		taken, urgent, me := r.Taken, r.Urgent, m.by
		if m.who == "ghms" {
			me = Brand() + " support" // the hotel isn't shown the person
		}
		switch m.Do {
		case "took":
			ok = taken != me
			taken = me
		case "gave_back":
			ok = taken != ""
			taken = ""
		case "urgent", "not_urgent":
			ok = urgent != (m.Do == "urgent")
			urgent = !urgent
		case "wrote", "looking", "resolved":
			if m.who != "guest" && taken == "" {
				taken = me
			}
		}
		if !ok {
			return false, bad("that is already so")
		}
		now, due, platform := stamp(s.now()), r.Due, r.Platform
		switch {
		case private:
		case next == "waiting_guest" || next == "resolved" || next == "closed":
			due = ""
		case m.Do == "ghms_asked":
			platform, due = true, stamp(s.now().Add(helpUsual))
		case m.Do == "looking":
			due = stamp(s.now().Add(helpUsual))
		case r.Status != "waiting_hotel" && r.Status != "looking": // their turn again
			due = s.helpDue(r.About, b)
		}
		// One message until the guest opens the page: five answers in a row
		// cost one SMS.
		answer := !private && (m.Do == "wrote" || m.Do == "resolved") && m.who != "guest"
		reach := answer && s.canTell(t) && (s.smsProvider().enabled() && NigerianNumber(b.Guest.Phone) != "" || s.emailProvider().enabled() && strings.Contains(b.Guest.Email, "@"))
		send := reach && (r.told == "" || r.seen >= r.told)
		link := ""
		if send {
			if link = s.freshLink(ctx, t.ID, b); link == "" {
				return false, errors.New("no booking link")
			}
		}
		toldAt, seen := r.told, r.seen
		if send {
			toldAt = now
		}
		if m.who == "guest" {
			seen = now
		}
		won, err := s.writeHelp(ctx, r, m, words, next, now, due, toldAt, seen, platform, private, taken, urgent, func(tx *sql.Tx) error {
			if !send {
				return nil
			}
			return s.guests.put(ctx, tx, guestJob{tenant: t.ID, purpose: "help", booking: r.Ref, dedupe: fmt.Sprintf("help|%d|%d", r.ID, r.Rev+1), Phone: b.Guest.Phone, Email: b.Guest.Email, Hotel: t.Name,
				Subject: "An answer about your booking " + r.Ref,
				SMS:     fitBest(t.Name, "{hotel}: you have an answer about booking "+r.Ref+". Read it: "+link+"/help", "{hotel}: answer about your booking: "+link+"/help"),
				Mail:    fmt.Sprintf("Dear %s,\n\nThere is an answer to your request %s about booking %s at %s.\n\nRead it and reply here:\n%s/help\n", b.Guest.Name, r.Code, r.Ref, t.Name, link)})
		})
		if err != nil {
			return false, err
		}
		if !won { // someone else changed it in between
			if m.who == "guest" && try < 5 {
				continue
			}
			return false, errHelpChanged
		}
		if send {
			s.guests.nudge()
		}
		if m.who == "guest" && (m.Do == "wrote" || m.Do == "ghms_asked") {
			if m.Do == "ghms_asked" {
				words = "They haven't had an answer yet, so they asked " + Brand() + " to look too."
			}
			s.tellHotelHelp(t, b, r, words)
		}
		return reach, nil
	}
}

func (s *Server) writeHelp(ctx context.Context, r helpRequest, m helpMove, words, next, now, due, told, seen string, platform, private bool, taken string, urgent bool, also func(*sql.Tx) error) (bool, error) {
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE guest_help SET taken_by=?,urgent=?,status=?,platform=?,rev=rev+1,due_at=?,told_at=?,seen_at=max(seen_at,?),updated_at=CASE WHEN ? THEN updated_at ELSE ? END WHERE id=? AND rev=?`,
		taken, urgent, next, platform, due, told, seen, private, now, r.ID, r.Rev)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO guest_help_log(help_id,who,did,by_name,words,private,once,created_at) VALUES(?,?,?,?,?,?,?,?)`, r.ID, m.who, m.Do, m.by, words, private, m.Once, now); err != nil {
		return false, err
	}
	if err := also(tx); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// tellHotelHelp says so on Telegram and, for a new request, by email. The
// request itself waits in the dashboard whether or not these arrive.
func (s *Server) tellHotelHelp(t Tenant, b hotel.Booking, r helpRequest, words string) {
	text := fmt.Sprintf("%s needs help with booking %s (%s): %s\n\nAnswer in your dashboard under Guest help.", b.Guest.Name, b.Ref, r.AboutName(), clip(words, 400))
	s.alertKind(t, "guest_help", text)
	if r.ID == 0 {
		s.tellOwner(t, "Booking "+b.Ref+": a guest needs help", text)
	}
}

// ---- the guest's page ----

type helpThread struct {
	helpRequest
	Lines   []helpLine
	CanGHMS bool   // late, and ghms.ng not asked yet
	DueText string // when the hotel should have answered
}

func (s *Server) helpRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /r/{token}/help", s.guestHelp)
	m.HandleFunc("POST /r/{token}/help", s.guestHelp)
	m.HandleFunc("POST /r/{token}/review", s.askAgain) // T195
	m.HandleFunc("GET /owner/api/help", s.ownerAuth(s.ownerHelpList))
	m.HandleFunc("GET /owner/api/help/{id}", s.ownerAuth(s.ownerHelp))
	m.HandleFunc("POST /owner/api/help/{id}", s.ownerAuth(s.ownerHelp))
	m.HandleFunc("POST /owner/api/help/new-link", s.ownerAuth(s.ownerNewLink)) // T190
	m.HandleFunc("GET /admin/api/help/{id}", s.adminMay("support", s.adminHelp))
	m.HandleFunc("POST /admin/api/help/{id}", s.adminMay("support", s.adminHelp))
}

func (s *Server) guestHelp(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	ctx, token := r.Context(), r.PathValue("token")
	post := r.Method == http.MethodPost
	if post && !s.limiter.allow("help|"+s.clientIP(r)) {
		http.Error(w, "Too many requests. Please wait a minute, then go back and send it again.", http.StatusTooManyRequests)
		return
	}
	rc, err := s.receipt(ctx, token)
	if err != nil {
		s.receiptPage(w, r, token, false) // says it isn't there
		return
	}
	status, msg := http.StatusOK, ""
	if post {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		r.ParseForm()
		f := r.PostForm
		code := f.Get("code")
		if once := f.Get("once"); len(once) < 8 || len(once) > 64 {
			err = bad("this page is out of date. Open it again")
		} else if code == "" {
			code, err = s.openHelp(ctx, rc, f.Get("about"), f.Get("words"), once)
		} else {
			var list []helpRequest
			// Only this booking's requests can be named.
			if list, err = s.helpList(ctx, `r.tenant_id=? AND r.booking_ref=? AND r.code=?`, rc.Tenant.ID, rc.Booking.Ref, code); err == nil && len(list) == 0 {
				err = hotel.ErrNotFound
			}
			if err == nil {
				_, err = s.moveHelp(ctx, list[0], helpMove{who: "guest", Do: f.Get("do"), Words: f.Get("words"), Once: f.Get("once")})
			}
		}
		if err == nil {
			http.Redirect(w, r, "/r/"+token+"/help#"+code, http.StatusSeeOther)
			return
		}
		switch hotel.CodeOf(err) {
		case "invalid":
			status, msg = http.StatusBadRequest, err.Error()
		case "conflict":
			status, msg = http.StatusConflict, err.Error()
		case "not_found":
			status, msg = http.StatusNotFound, "We can't find that request."
		default:
			s.log.Error("guest help", "err", err)
			status, msg = http.StatusInternalServerError, "Something went wrong and your message was not sent. Please try again, or call the hotel."
		}
	}
	list, err := s.helpList(ctx, `r.tenant_id=? AND r.booking_ref=? ORDER BY r.status='closed',r.updated_at DESC,r.id DESC`, rc.Tenant.ID, rc.Booking.Ref)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	threads, open := []helpThread{}, 0
	for _, x := range list {
		th := helpThread{helpRequest: x, CanGHMS: x.Late && !x.Platform, DueText: lagosTime(x.Due)}
		if th.Lines, err = s.helpLog(ctx, x.ID, false, 0); err != nil {
			s.writeErr(w, err)
			return
		}
		if x.Status != "closed" && x.Status != "resolved" {
			open++
		}
		threads = append(threads, th)
	}
	if !post {
		s.control.db.ExecContext(ctx, `UPDATE guest_help SET seen_at=? WHERE tenant_id=? AND booking_ref=? AND told_at>seen_at`, stamp(s.now()), rc.Tenant.ID, rc.Booking.Ref)
	}
	s.page(w, status, "help", map[string]any{"R": rc, "Threads": threads, "About": helpAbout, "CanAsk": open < helpOpenMost && len(list) < helpAllMost && rc.Booking.CheckOut >= lagosDate(s.now().AddDate(0, 0, -helpDays)),
		"Error": msg, "Form": r.PostForm, "Once": shortToken(), "Brand": Brand(), "WhatsApp": s.whatsappLink(ctx, rc.Tenant, "Hello "+rc.Tenant.Name+", I need help with booking "+rc.Booking.Ref+".")})
}

// helpWaiting says whether the hotel has answered something the guest has
// not opened, or how many requests are open, for the booking page's button.
func (s *Server) helpWaiting(ctx context.Context, tenant int64, ref string) (answered bool, open int) {
	s.control.db.QueryRowContext(ctx, `SELECT coalesce(max(status IN ('waiting_guest','resolved') AND updated_at>seen_at),0),coalesce(sum(status NOT IN ('resolved','closed')),0) FROM guest_help WHERE tenant_id=? AND booking_ref=?`, tenant, ref).Scan(&answered, &open)
	return answered, open
}

// ---- the hotel's side ----

// helpFull is a request with the booking beside it, read from the hotel's own
// records now.
func (s *Server) helpFull(ctx context.Context, t Tenant, r helpRequest, before int64) (map[string]any, error) {
	out := map[string]any{"request": r, "about": r.AboutName()}
	lines, err := s.helpLog(ctx, r.ID, true, before)
	if err != nil {
		return nil, err
	}
	out["log"], out["earlier"] = lines, false
	if len(lines) == helpLogMost {
		var more bool
		if err := s.control.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM guest_help_log WHERE help_id=? AND id<?)`, r.ID, lines[0].ID).Scan(&more); err != nil {
			return nil, err
		}
		out["earlier"] = more
	}
	if before != 0 {
		return out, nil // only the older lines
	}
	// How the last message to this guest is doing: "waiting", "sent" (the SMS
	// or email company took it, which is not the guest reading it) or "failed".
	out["message"] = s.messageState(ctx, t.ID, r.Ref, "help")
	h, err := s.hotelDB(t)
	if err != nil {
		return nil, err
	}
	f, err := h.StayFolio(ctx, r.Ref)
	if hotel.CodeOf(err) == "not_found" {
		return out, nil // a hotel PC's copy without this booking: the words still show
	}
	if err != nil {
		return nil, err
	}
	b := f.Booking
	out["booking"] = map[string]any{"guest": b.Guest.Name, "phone": b.Guest.Phone, "room": b.RoomType, "check_in": b.CheckIn, "check_out": b.CheckOut, "status": b.Status,
		"total_kobo": f.BalanceKobo + f.PaymentsKobo - f.RefundsKobo, "paid_kobo": f.PaymentsKobo, "refunded_kobo": f.RefundsKobo, "balance_kobo": f.BalanceKobo}
	return out, nil
}

func helpPageNo(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	return min(max(n, 1), 1000)
}

func (s *Server) ownerHelpList(w http.ResponseWriter, r *http.Request, t Tenant) {
	v, err := s.hotelHelpList(r.Context(), t, r.URL.Query().Get("show"), helpPageNo(r))
	s.reply(w, v, err)
}

// hotelHelpList is a page of a hotel's requests: those to answer, the most
// pressing first, those nobody took (show "free") or those sorted out (show
// "done").
func (s *Server) hotelHelpList(ctx context.Context, t Tenant, show string, page int) (map[string]any, error) {
	where, order := `r.tenant_id=? AND r.status IN ('waiting_hotel','looking','waiting_guest')`, `r.status='waiting_guest',r.urgent DESC,r.due_at,r.id`
	switch show {
	case "done":
		where, order = `r.tenant_id=? AND r.status IN ('resolved','closed')`, helpDoneOrder
	case "free": // nobody is dealing with it yet
		where = `r.tenant_id=? AND r.status IN ('waiting_hotel','looking') AND r.taken_by=''`
	}
	var total int
	if err := s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM guest_help r WHERE `+where, t.ID).Scan(&total); err != nil {
		return nil, err
	}
	list, err := s.helpList(ctx, where+` ORDER BY `+order+` LIMIT ? OFFSET ?`, t.ID, helpPageSize, (page-1)*helpPageSize)
	if err != nil {
		return nil, err
	}
	h, err := s.hotelDB(t)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, x := range list {
		one := map[string]any{"request": x, "about": x.AboutName()}
		if b, err := h.Stay(ctx, x.Ref); err == nil {
			one["guest"], one["room"], one["check_in"], one["check_out"] = b.Guest.Name, b.RoomType, b.CheckIn, b.CheckOut
		}
		items = append(items, one)
	}
	return map[string]any{"items": items, "page": page, "size": helpPageSize, "total": total}, nil
}

// helpToAnswer counts the requests waiting for this hotel.
func (s *Server) helpToAnswer(ctx context.Context, tenant int64) (n int) {
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM guest_help WHERE tenant_id=? AND status IN ('waiting_hotel','looking')`, tenant).Scan(&n)
	return n
}

func (s *Server) ownerHelp(w http.ResponseWriter, r *http.Request, t Tenant) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var m *helpMove
	if r.Method == http.MethodPost {
		m = &helpMove{}
		if err := readJSON(w, r, m, 16<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		m.who, m.by = "hotel", "Owner"
	}
	v, err := s.hotelHelp(r.Context(), t, id, m, helpBefore(r))
	s.reply(w, v, err)
}

// helpBefore is the line a longer conversation is read back from.
func helpBefore(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	return max(n, 0)
}

// hotelHelp opens one of a hotel's own requests, after a move when m is one.
func (s *Server) hotelHelp(ctx context.Context, t Tenant, id int64, m *helpMove, before int64) (map[string]any, error) {
	return s.oneHelp(ctx, t, `r.id=? AND r.tenant_id=?`, []any{id, t.ID}, m, before)
}

// adminHelp is ghms.ng support's side: only requests a guest asked ghms.ng
// to look at.
func (s *Server) adminHelp(w http.ResponseWriter, r *http.Request, a Admin) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var tenant int64
	if s.control.db.QueryRowContext(r.Context(), `SELECT tenant_id FROM guest_help WHERE id=? AND platform=1`, id).Scan(&tenant) != nil {
		s.writeErr(w, hotel.ErrNotFound)
		return
	}
	t, err := s.control.TenantByID(r.Context(), tenant)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var m *helpMove
	if r.Method == http.MethodPost {
		m = &helpMove{}
		if err := readJSON(w, r, m, 16<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		m.who, m.by = "ghms", a.Email
	}
	v, err := s.oneHelp(r.Context(), t, `r.id=? AND r.platform=1`, []any{id}, m, helpBefore(r))
	if err != nil {
		s.writeErr(w, err)
		return
	}
	if m != nil {
		if err := s.control.RecordAdmin(r.Context(), a, "guest_help_"+m.Do, t.ID, v["request"].(helpRequest).Code); err != nil {
			s.log.Error("admin record", "err", err)
		}
	}
	v["hotel"], v["hotel_id"], v["hotel_phone"] = t.Name, t.ID, t.Phone
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) oneHelp(ctx context.Context, t Tenant, where string, args []any, m *helpMove, before int64) (map[string]any, error) {
	one := func() (helpRequest, error) {
		return s.scanHelp(s.control.db.QueryRowContext(ctx, `SELECT `+helpCols+` FROM guest_help r WHERE `+where, args...))
	}
	x, err := one()
	if err != nil {
		return nil, err
	}
	told := false
	if m != nil {
		if told, err = s.moveHelp(ctx, x, *m); err != nil {
			return nil, err
		}
		if x, err = one(); err != nil {
			return nil, err
		}
	}
	full, err := s.helpFull(ctx, t, x, before)
	if err != nil {
		return nil, err
	}
	if m != nil {
		full["told"] = told
	}
	return full, nil
}

// forgetHelp empties the words of requests closed longer ago than the
// operator chose to keep them (HMS_HELP_KEEP_DAYS). It is off until they
// choose. What was asked about, when, and what was done stay on record; an
// open request, or one the guest can still open again, is never touched. A
// little at a time, so it holds nothing up.
func (s *Server) forgetHelp(ctx context.Context) (int64, error) {
	if s.cfg.HelpKeepDays <= 0 {
		return 0, nil
	}
	before := stamp(s.now().AddDate(0, 0, -max(s.cfg.HelpKeepDays, helpDays)))
	res, err := s.control.db.ExecContext(ctx, `UPDATE guest_help_log SET words='' WHERE id IN (SELECT l.id FROM guest_help_log l JOIN guest_help r ON r.id=l.help_id
		WHERE r.status IN ('resolved','closed') AND r.updated_at<? AND l.words!='' LIMIT 500)`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
