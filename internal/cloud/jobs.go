package cloud

// Hospitality jobs (T137). Registered hotels advertise jobs from the owner
// dashboard; anyone can apply with a short form or call the hotel. People
// looking for work post what they want after a code (T151: by email while SMS isn't set up); the public sees
// their first name, the work and the place, and only registered hotels see
// their phone. Nothing here is a file upload: no CVs are kept.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// jobRoles are the kinds of work, in the words hotels use. The key is kept;
// the name is shown.
var jobRoles = [][2]string{
	{"front_desk", "Receptionist / front desk"},
	{"housekeeping", "Housekeeper / room attendant"},
	{"cook", "Cook / chef"},
	{"waiter", "Waiter / steward"},
	{"bar", "Bartender"},
	{"security", "Security guard"},
	{"laundry", "Laundry attendant"},
	{"cleaner", "Cleaner"},
	{"maintenance", "Maintenance / technician"},
	{"driver", "Driver"},
	{"manager", "Hotel manager / supervisor"},
	{"accounts", "Accountant / cashier"},
	{"store", "Storekeeper"},
	{"sales", "Sales and marketing"},
	{"other", "Other hotel work"},
}

var jobKinds = [][2]string{{"full_time", "Full-time"}, {"part_time", "Part-time"}, {"contract", "Contract"}, {"internship", "Internship / training"}}

func roleName(k string) string { return pairName(jobRoles, k) }
func kindName(k string) string { return pairName(jobKinds, k) }

func pairName(list [][2]string, k string) string {
	for _, p := range list {
		if p[0] == k {
			return p[1]
		}
	}
	return ""
}

func validState(st string) bool {
	for _, x := range guide.States {
		if x == st {
			return true
		}
	}
	return false
}

// Limits.
const (
	maxOpenJobs     = 20 // open adverts a hotel may have at once
	jobDaysDefault  = 30 // an advert shows this long unless the hotel says otherwise
	jobDaysMax      = 90
	seekerDays      = 60  // a job seeker's post shows this long; posting again renews it
	keepAppsDays    = 180 // applications are deleted after this
	jobCodesPerDay  = 3   // codes a phone or an email may get a day
	jobCodeTries    = 5
	jobsPerPage     = 20
	jobCodeLifetime = 10 * time.Minute
)

// JobAd is one advert.
type JobAd struct {
	ID           int64  `json:"id"`
	TenantID     int64  `json:"-"`
	Title        string `json:"title"`
	Role         string `json:"role"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	Town         string `json:"town"`
	Area         string `json:"area"`
	PayMin       int64  `json:"pay_min_kobo"`
	PayMax       int64  `json:"pay_max_kobo"`
	Details      string `json:"details"`
	Phone        string `json:"phone"`
	ClosesOn     string `json:"closes_on"`
	Open         bool   `json:"open"`
	Removed      string `json:"removed_reason,omitempty"`
	Hold         string `json:"hold,omitempty"` // T152: "scan" or "reports" while a person must look
	BoostedUntil string `json:"boosted_until,omitempty"`
	Promoted     bool   `json:"promoted"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
	// For pages and the dashboard.
	Hotel    string `json:"hotel,omitempty"`
	HotelURL string `json:"hotel_url,omitempty"`
	Apps     int    `json:"applications"`
	NewApps  int    `json:"new_applications"`
	Fresh    bool   `json:"-"` // posted in the last three days
	LeftDays int    `json:"-"` // days until the last day, 0 = today
}

func (a JobAd) RoleName() string { return roleName(a.Role) }
func (a JobAd) KindName() string { return kindName(a.Kind) }

// URL is the advert's page on ghms.ng.
func (a JobAd) URL() string { return fmt.Sprintf("/jobs/%d/%s", a.ID, urlWords(a.Title+" "+a.Town)) }

// Where is "Area, Town, State" as far as it is known.
func (a JobAd) Where() string {
	var p []string
	for _, x := range []string{a.Area, a.Town, place(a.State)} {
		if x != "" && (len(p) == 0 || !strings.EqualFold(p[len(p)-1], x)) {
			p = append(p, x)
		}
	}
	return strings.Join(p, ", ")
}

// Pay is the monthly pay in words, or "".
func (a JobAd) Pay() string {
	switch {
	case a.PayMin > 0 && a.PayMax > a.PayMin:
		return Naira(a.PayMin) + " to " + Naira(a.PayMax) + " a month"
	case a.PayMin > 0:
		return Naira(a.PayMin) + " a month"
	case a.PayMax > 0:
		return "Up to " + Naira(a.PayMax) + " a month"
	}
	return ""
}

// Initials are the hotel's, for the mark beside each job: "PC".
func (a JobAd) Initials() string { return initials(a.Hotel) }

func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		r := []rune(w)
		if len(out) < 2 && unicode.IsLetter(r[0]) {
			out = append(out, unicode.ToUpper(r[0]))
		}
	}
	return string(out)
}

// Dial is the phone as people type it: 0803…
func (a JobAd) Dial() string { return localNumber(a.Phone) }

func localNumber(p string) string {
	if strings.HasPrefix(p, "+234") {
		return "0" + p[4:]
	}
	return p
}

// urlWords makes "Front desk, Ikeja" into "front-desk-ikeja".
func urlWords(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) && r < 128 || unicode.IsDigit(r) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
		if b.Len() > 60 {
			break
		}
	}
	if b.Len() == 0 {
		return "job"
	}
	return b.String()
}

// jobRows and jobRow run a query with @names; extra values follow for any
// plain ? at its end (LIMIT and OFFSET).
func (s *Server) jobRows(ctx context.Context, q string, v vals, extra ...any) (*sql.Rows, error) {
	q, args := v.named(q)
	return s.control.db.QueryContext(ctx, q, append(args, extra...)...)
}

func (s *Server) jobRow(ctx context.Context, q string, v vals) *sql.Row {
	q, args := v.named(q)
	return s.control.db.QueryRowContext(ctx, q, args...)
}

func (s *Server) today() string { return s.now().In(lagos()).Format("2006-01-02") }

// ---- saving and reading adverts ----

const jobCols = `a.id,a.tenant_id,a.title,a.role,a.kind,a.state,a.town,a.area,a.pay_min_kobo,a.pay_max_kobo,a.details,a.phone,a.closes_on,a.open,a.removed_reason,a.hold,a.boosted_until,a.created_at,a.updated_at,t.name,t.slug`

func (s *Server) scanJob(sc interface{ Scan(...any) error }) (JobAd, error) {
	var a JobAd
	var slug string
	err := sc.Scan(&a.ID, &a.TenantID, &a.Title, &a.Role, &a.Kind, &a.State, &a.Town, &a.Area, &a.PayMin, &a.PayMax, &a.Details, &a.Phone, &a.ClosesOn, &a.Open, &a.Removed, &a.Hold, &a.BoostedUntil, &a.CreatedAt, &a.UpdatedAt, &a.Hotel, &slug)
	a.HotelURL = s.HotelURL(slug)
	a.Promoted = a.BoostedUntil > stamp(s.now())
	if t, e := time.Parse(time.RFC3339, a.CreatedAt); e == nil {
		a.Fresh = s.now().Sub(t) < 72*time.Hour
	}
	if last, e := time.Parse("2006-01-02", a.ClosesOn); e == nil {
		today, _ := time.Parse("2006-01-02", s.today())
		a.LeftDays = int(last.Sub(today).Hours() / 24)
	}
	return a, err
}

// liveJob picks adverts anyone may see: open, not past their last day, not
// taken down or waiting for a person (T152), from a hotel whose page is public.
const liveJob = `a.open=1 AND a.removed_reason='' AND a.hold='' AND a.closes_on>=@today AND ` + publicHotel

// saveJob adds an advert or changes one of the hotel's own.
func (s *Server) saveJob(ctx context.Context, t Tenant, in JobAd) (JobAd, error) {
	in.Title = clip(oneLine(in.Title), 80)
	in.Town = clip(oneLine(in.Town), 60)
	in.Area = clip(oneLine(in.Area), 60)
	in.Details = clip(strings.TrimSpace(in.Details), 2000)
	switch {
	case len(in.Title) < 3:
		return in, bad("Give the job a title, like “Receptionist”")
	case roleName(in.Role) == "":
		return in, bad("Choose the kind of work")
	case kindName(in.Kind) == "":
		return in, bad("Choose full-time, part-time, contract or internship")
	case !validState(in.State):
		return in, bad("Choose the state")
	case in.Town == "":
		return in, bad("Say which town the job is in")
	case in.PayMin < 0 || in.PayMax < 0 || in.PayMin > 100_000_000_00 || in.PayMax > 100_000_000_00:
		return in, bad("Check the pay")
	case in.PayMax > 0 && in.PayMin > in.PayMax:
		return in, bad("The lowest pay is more than the highest")
	}
	phone := mobile(in.Phone)
	if in.Phone != "" && phone == "" {
		return in, bad("Enter a Nigerian mobile number with 11 digits, like 0803 123 4567, or leave it empty")
	}
	if phone == "" {
		phone = mobile(t.Phone)
	}
	in.Phone = phone
	if c := s.jobSettings(ctx); !c.Show || !c.Ads {
		return in, bad("Posting jobs is paused by %s for now. Jobs you have already posted are not changed", Brand())
	}
	today := s.today()
	if in.ClosesOn == "" {
		in.ClosesOn = s.now().In(lagos()).AddDate(0, 0, jobDaysDefault).Format("2006-01-02")
	}
	last, err := time.Parse("2006-01-02", in.ClosesOn)
	if err != nil || in.ClosesOn < today {
		return in, bad("The last day must be today or later")
	}
	if last.Sub(s.now().In(lagos()).Truncate(24*time.Hour)) > jobDaysMax*24*time.Hour {
		return in, bad("An advert can show for up to %d days. Post it again after that", jobDaysMax)
	}
	now := stamp(s.now())
	db := s.control.db
	look, held, why := s.scanArgs(in.Title, in.Details, max(in.PayMin, in.PayMax), in.Role == "manager" || in.Role == "accounts") // T152
	if in.ID == 0 {
		var open int
		db.QueryRowContext(ctx, `SELECT count(*) FROM job_ads WHERE tenant_id=? AND open=1 AND closes_on>=?`, t.ID, today).Scan(&open)
		if open >= maxOpenJobs {
			return in, bad("You have %d open jobs. Close one first", open)
		}
		hold := ""
		if held {
			hold = "scan"
		}
		res, err := db.ExecContext(ctx, `INSERT INTO job_ads(tenant_id,title,role,kind,state,town,area,pay_min_kobo,pay_max_kobo,details,phone,closes_on,open,created_at,updated_at,scan,scan_why,hold) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?,?)`,
			t.ID, in.Title, in.Role, in.Kind, in.State, in.Town, in.Area, in.PayMin, in.PayMax, in.Details, in.Phone, in.ClosesOn, now, now, look[0], why, hold)
		if err != nil {
			return in, err
		}
		in.ID, _ = res.LastInsertId()
	} else {
		res, err := db.ExecContext(ctx, `UPDATE job_ads SET title=?,role=?,kind=?,state=?,town=?,area=?,pay_min_kobo=?,pay_max_kobo=?,details=?,phone=?,closes_on=?,open=1,updated_at=?,`+scanSQL+` WHERE id=? AND tenant_id=? AND removed_reason=''`,
			append(append([]any{in.Title, in.Role, in.Kind, in.State, in.Town, in.Area, in.PayMin, in.PayMax, in.Details, in.Phone, in.ClosesOn, now}, look...), in.ID, t.ID)...)
		if err != nil {
			return in, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return in, hotel.ErrNotFound
		}
	}
	saved, err := s.hotelJob(ctx, t.ID, in.ID)
	if err == nil && saved.Hold == "scan" {
		s.jobAlert(ctx, "A job advert waits for you", saved.Title+" at "+t.Name+"\n"+why+"\nIt is hidden until you decide.")
	}
	return saved, err
}

// phoneLike finds a phone number typed into words anyone can read.
var phoneLike = regexp.MustCompile(`(?:\+?\d[\s.-]?){7,}`)

// noNumbers keeps phone numbers out of a job seeker's public words: only
// registered hotels may see the phone (T137).
func noNumbers(s string) string { return phoneLike.ReplaceAllString(s, "[number removed] ") }

// day shows "2026-12-24" or a timestamp as "24 Dec 2026".
func day(v string) string {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.In(lagos()).Format("2 Jan 2006")
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t.Format("2 Jan 2006")
	}
	return v
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func (s *Server) hotelJob(ctx context.Context, tenant, id int64) (JobAd, error) {
	a, err := s.scanJob(s.control.db.QueryRowContext(ctx, `SELECT `+jobCols+` FROM job_ads a JOIN tenants t ON t.id=a.tenant_id WHERE a.id=? AND a.tenant_id=?`, id, tenant))
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

// ---- public pages ----

func (s *Server) jobRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /jobs", s.jobsClosed(s.jobsPage))
	m.HandleFunc("GET /jobs/{id}/{words}", s.jobsClosed(s.jobPage))
	m.HandleFunc("POST /jobs/{id}/{words}", s.jobsClosed(s.jobApply))
	m.HandleFunc("GET /jobs/people", s.jobsClosed(s.jobPeople))
	m.HandleFunc("GET /jobs/post", s.jobsClosed(s.jobPostForm))
	m.HandleFunc("POST /jobs/post", s.jobsClosed(s.jobPostStart))
	m.HandleFunc("POST /jobs/report", s.jobsClosed(s.jobReport)) // T152
	m.HandleFunc("POST /jobs/boost", s.jobsClosed(s.jobBoostStart))
	m.HandleFunc("GET /jobs/paid", s.jobPaidPage)
	m.HandleFunc("POST /jobs/code", s.jobCodeCheck)
	m.HandleFunc("GET /jobs/remove", s.jobRemoveForm)
	m.HandleFunc("POST /jobs/remove", s.jobRemoveStart)
}

// jobsPage page shows open jobs, newest first, with filters.
func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, where, v := jobFilter(q)
	v = v.with("today", s.today())
	n, _ := strconv.Atoi(q.Get("page"))
	if n < 1 {
		n = 1
	}
	var total int
	if err := s.jobRow(r.Context(), `SELECT count(*) FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+liveJob+where, v).Scan(&total); err != nil {
		s.writeErr(w, err)
		return
	}
	pager, ok := paginate("/jobs", q, n, jobsPerPage, total)
	if !ok && n > 1 {
		http.Redirect(w, r, pageURL("/jobs", q, 1), http.StatusSeeOther)
		return
	}
	rows, err := s.jobRows(r.Context(), `SELECT `+jobCols+` FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+liveJob+where+` ORDER BY a.boosted_until>@now DESC, a.created_at DESC, a.id DESC LIMIT ? OFFSET ?`, v.with("now", stamp(s.now())), jobsPerPage, (n-1)*jobsPerPage)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	var list []JobAd
	for rows.Next() {
		if a, err := s.scanJob(rows); err == nil {
			list = append(list, a)
		}
	}
	rows.Close()
	title := "Hotel jobs in Nigeria"
	if f.State != "" {
		title = "Hotel jobs in " + jobPlace(f)
	}
	if f.Role != "" {
		title = roleName(f.Role) + " jobs" + strings.TrimPrefix(title, "Hotel jobs")
	}
	d := map[string]any{"View": "jobs", "F": f, "Jobs": list, "Pager": pager, "Canonical": s.cfg.PublicURL + pageURL("/jobs", q, n),
		"Desc": "Jobs at hotels across Nigeria: reception, housekeeping, kitchen, bar, security and more. Apply online or call the hotel."}
	if f.Town != "" || n > 1 && total == 0 {
		d["NoIndex"] = true
	}
	links := make([]string, len(list))
	for i, a := range list {
		links[i] = s.cfg.PublicURL + a.URL()
	}
	d["Schema"] = graph(s.trail(crumb{"Home", "/"}, crumb{"Hotel jobs", "/jobs"}), itemList(links))
	s.jobsRender(w, r, http.StatusOK, title, d)
}

type jobFilters struct{ State, Town, Role string }

// jobFilter reads ?state=&town=&role= into SQL.
func jobFilter(q url.Values) (jobFilters, string, vals) {
	f := jobFilters{State: q.Get("state"), Town: clip(oneLine(q.Get("town")), 60), Role: q.Get("role")}
	where, v := "", vals{}
	if validState(f.State) {
		where, v = where+` AND a.state=@state`, v.with("state", f.State)
	} else {
		f.State = ""
	}
	if f.Town != "" {
		where, v = where+` AND a.town=@town COLLATE NOCASE`, v.with("town", f.Town)
	}
	if roleName(f.Role) != "" {
		where, v = where+` AND a.role=@role`, v.with("role", f.Role)
	} else {
		f.Role = ""
	}
	return f, where, v
}

func jobPlace(f jobFilters) string {
	if f.Town != "" {
		return f.Town + ", " + place(f.State)
	}
	return place(f.State)
}

func (s *Server) liveJobByID(ctx context.Context, id int64) (JobAd, error) {
	v := vals{}.with("today", s.today()).with("id", id)
	a, err := s.scanJob(s.jobRow(ctx, `SELECT `+jobCols+` FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE a.id=@id AND `+liveJob, v))
	if errors.Is(err, sql.ErrNoRows) {
		return a, hotel.ErrNotFound
	}
	return a, err
}

// jobPage is one advert with its apply form.
func (s *Server) jobPage(w http.ResponseWriter, r *http.Request) { s.jobShow(w, r, "", false) }

func (s *Server) jobShow(w http.ResponseWriter, r *http.Request, msg string, sent bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a, err := s.liveJobByID(r.Context(), id)
	if err != nil {
		if !errors.Is(err, hotel.ErrNotFound) {
			s.writeErr(w, err)
			return
		}
		// A job that was posted and has closed is gone for good (410), so
		// search engines drop it quickly; one that never was is not found.
		status := http.StatusNotFound
		var n int
		s.control.db.QueryRowContext(r.Context(), `SELECT count(*) FROM job_ads WHERE id=? AND hold=''`, id).Scan(&n) // a job waiting for a person may still go up: not gone
		if n > 0 {
			status = http.StatusGone
		}
		s.jobsRender(w, r, status, "Job not found", map[string]any{"View": "gone"})
		return
	}
	if r.Method == http.MethodGet && r.PathValue("words") != urlWords(a.Title+" "+a.Town) {
		http.Redirect(w, r, a.URL(), http.StatusMovedPermanently)
		return
	}
	status := http.StatusOK
	if msg != "" {
		status = http.StatusBadRequest
	}
	d := map[string]any{"View": "job", "J": a, "Error": msg, "Sent": sent, "Canonical": s.cfg.PublicURL + a.URL(),
		"Desc": clip(a.Title+" at "+a.Hotel+", "+a.Where()+". "+oneLine(a.Details), 155),
		"Name": r.PostFormValue("name"), "Phone": r.PostFormValue("phone"), "Town": r.PostFormValue("town"), "Note": r.PostFormValue("note"),
		"Schema": s.jobSchema(a)}
	if sent || msg != "" {
		d["Private"] = true
	}
	s.jobsRender(w, r, status, a.Title+" at "+a.Hotel, d)
}

// jobSchema tells search engines this is a job, so it can show in Google's
// job search. Only what the hotel wrote.
func (s *Server) jobSchema(a JobAd) template.JS {
	posted, _ := time.Parse(time.RFC3339, a.CreatedAt)
	m := map[string]any{"@type": "JobPosting", "title": a.Title,
		"description":        jobDescription(a),
		"datePosted":         posted.In(lagos()).Format("2006-01-02"),
		"validThrough":       a.ClosesOn + "T23:59:59+01:00",
		"employmentType":     map[string]string{"full_time": "FULL_TIME", "part_time": "PART_TIME", "contract": "CONTRACTOR", "internship": "INTERN"}[a.Kind],
		"hiringOrganization": map[string]any{"@type": "Organization", "name": a.Hotel, "sameAs": a.HotelURL},
		"jobLocation": map[string]any{"@type": "Place", "address": map[string]any{"@type": "PostalAddress", "addressLocality": a.Town,
			"addressRegion": place(a.State), "addressCountry": "NG"}},
		"directApply": true}
	if a.PayMin > 0 || a.PayMax > 0 {
		val := map[string]any{"@type": "QuantitativeValue", "unitText": "MONTH"}
		if a.PayMin > 0 {
			val["minValue"] = a.PayMin / 100
		}
		if a.PayMax > 0 {
			val["maxValue"] = a.PayMax / 100
		}
		m["baseSalary"] = map[string]any{"@type": "MonetaryAmount", "currency": "NGN", "value": val}
	}
	return graph(s.trail(crumb{"Home", "/"}, crumb{"Hotel jobs", "/jobs"}, crumb{a.Title, a.URL()}), m)
}

func jobDescription(a JobAd) string {
	d := a.Details
	if d == "" {
		d = a.Title + " (" + strings.ToLower(a.KindName()) + ") at " + a.Hotel + ", " + a.Where() + "."
	}
	return d
}

// jobApply takes an application. The hotel sees it on its dashboard and,
// if it has Telegram alerts, hears of it at once.
func (s *Server) jobApply(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	r.ParseForm()
	if r.PostForm.Get("website") != "" { // a field people never see; robots fill it
		s.jobShow(w, r, "", true)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	a, err := s.liveJobByID(r.Context(), id)
	if err != nil {
		s.jobShow(w, r, "", false)
		return
	}
	if !s.limiter.allow("jobapply|" + s.clientIP(r)) {
		s.jobShow(w, r, "Too many applications from here. Please wait a minute and try again.", false)
		return
	}
	name, town, note := clip(oneLine(r.PostForm.Get("name")), 80), clip(oneLine(r.PostForm.Get("town")), 60), clip(strings.TrimSpace(r.PostForm.Get("note")), 1000)
	phone := mobile(r.PostForm.Get("phone"))
	switch {
	case len(name) < 2:
		s.jobShow(w, r, "Write your name.", false)
		return
	case phone == "":
		s.jobShow(w, r, "Enter a Nigerian mobile number with 11 digits, like 0803 123 4567.", false)
		return
	}
	_, err = s.control.db.ExecContext(r.Context(), `INSERT INTO job_applications(job_id,tenant_id,name,phone,town,note,created_at) VALUES(?,?,?,?,?,?,?)`,
		a.ID, a.TenantID, name, phone, town, note, stamp(s.now()))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			s.jobShow(w, r, "You have already applied for this job with that phone number. The hotel will call you if they want to meet.", false)
			return
		}
		s.writeErr(w, err)
		return
	}
	s.did(r, "Applied for a job", a.Title, a.TenantID)
	if t, err := s.control.TenantByID(r.Context(), a.TenantID); err == nil {
		go s.alert(t, "New job application: "+name+" applied for "+a.Title+". See it under Jobs on your dashboard.")
	}
	s.jobShow(w, r, "", true)
}

// jobPeople is the list of people looking for work. Their phones are kept
// for registered hotels, who see them on the owner dashboard.
func (s *Server) jobPeople(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, where, v := seekerFilter(q)
	n, _ := strconv.Atoi(q.Get("page"))
	if n < 1 {
		n = 1
	}
	list, total, err := s.seekers(r.Context(), where, v, n, false)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	pager, _ := paginate("/jobs/people", q, n, jobsPerPage, total)
	// Names of private people stay out of search engines.
	s.jobsRender(w, r, http.StatusOK, "People looking for hotel work", map[string]any{"View": "people", "F": f, "People": list, "Pager": pager, "NoIndex": true})
}

// Seeker is someone looking for work.
type Seeker struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Phone     string `json:"phone,omitempty"`
	Checked   bool   `json:"phone_checked"` // by SMS; false when only an email was confirmed
	Role      string `json:"role"`
	State     string `json:"state"`
	Town      string `json:"town"`
	Details   string `json:"details"`
	ExpiresOn string `json:"expires_on"`
	UpdatedAt string `json:"updated_at"`
	Promoted  bool   `json:"promoted"`
}

func (p Seeker) RoleName() string { return roleName(p.Role) }

// Short is the name as the public sees it: "Ada O."
func (p Seeker) Short() string {
	f := strings.Fields(p.Name)
	if len(f) == 0 {
		return ""
	}
	out := f[0]
	if len(f) > 1 {
		r := []rune(f[len(f)-1])
		out += " " + strings.ToUpper(string(r[0])) + "."
	}
	return out
}

func (p Seeker) Where() string { return p.Town + ", " + place(p.State) }

// Initials are for the round mark beside a person: "AO" from "Ada O.".
func (p Seeker) Initials() string { return initials(p.Name) }

func seekerFilter(q url.Values) (jobFilters, string, vals) {
	f, where, v := jobFilter(q)
	return f, strings.ReplaceAll(where, "a.", "p."), v
}

func (s *Server) seekers(ctx context.Context, where string, v vals, n int, withPhone bool) ([]Seeker, int, error) {
	v = v.with("today", s.today())
	live := `p.removed_reason='' AND p.hold='' AND p.expires_on>=@today`
	var total int
	if err := s.jobRow(ctx, `SELECT count(*) FROM job_seekers p WHERE `+live+where, v).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.jobRows(ctx, `SELECT id,name,phone,email='',role,state,town,details,expires_on,updated_at,boosted_until>@now FROM job_seekers p WHERE `+live+where+` ORDER BY p.boosted_until>@now DESC, p.updated_at DESC, p.id DESC LIMIT ? OFFSET ?`, v.with("now", stamp(s.now())), jobsPerPage, (n-1)*jobsPerPage)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Seeker
	for rows.Next() {
		var p Seeker
		if rows.Scan(&p.ID, &p.Name, &p.Phone, &p.Checked, &p.Role, &p.State, &p.Town, &p.Details, &p.ExpiresOn, &p.UpdatedAt, &p.Promoted) == nil {
			if !withPhone {
				p.Phone, p.Name = "", p.Short()
			}
			out = append(out, p)
		}
	}
	return out, total, rows.Err()
}

// ---- a job seeker posts, after a code ----

type seekerPost struct{ Name, Phone, Email, Role, State, Town, Details string }

// jobBy is how a job seeker proves who they are: a code by SMS, by email
// while SMS isn't set up (T151), or "" when neither works.
// The admin can switch either off, or posting as a whole (T152).
func (s *Server) jobBy() string {
	c := s.jobSettings(context.Background())
	switch {
	case !c.Show || !c.People:
		return ""
	case c.SMS && s.otpVia() != nil:
		return "sms"
	case c.Email && s.emailProvider().enabled():
		return "email"
	}
	return ""
}

// removeBy is the same for taking one's own post down, which no switch stops.
func (s *Server) removeBy() string {
	switch {
	case s.otpVia() != nil:
		return "sms"
	case s.emailProvider().enabled():
		return "email"
	}
	return ""
}

// maskedEmail is enough to recognise one's own address: "ch•••@gmail.com".
func maskedEmail(e string) string {
	name, at, ok := strings.Cut(e, "@")
	if !ok || name == "" {
		return ""
	}
	return name[:min(2, len(name))] + "•••@" + at
}

func jobMasked(phone, email string) string {
	if email != "" {
		return maskedEmail(email)
	}
	return guide.Masked(phone)
}

func (s *Server) jobPostForm(w http.ResponseWriter, r *http.Request) {
	s.jobsRender(w, r, http.StatusOK, "Post the hotel work you want", map[string]any{"View": "post", "P": seekerPost{State: r.URL.Query().Get("state")}, "By": s.jobBy(),
		"Desc": "Looking for work in a hotel? Post the job you want and where. Hotels on " + Brand() + " can call you."})
}

func (s *Server) jobPostStart(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	r.ParseForm()
	p := seekerPost{Name: clip(oneLine(r.PostForm.Get("name")), 80), Phone: r.PostForm.Get("phone"), Email: clip(r.PostForm.Get("email"), 160), Role: r.PostForm.Get("role"), State: r.PostForm.Get("state"),
		Town: clip(oneLine(r.PostForm.Get("town")), 60), Details: noNumbers(clip(strings.TrimSpace(r.PostForm.Get("details")), 600))}
	again := func(msg string) {
		s.jobsRender(w, r, http.StatusBadRequest, "Post the hotel work you want", map[string]any{"View": "post", "P": p, "Error": msg, "By": s.jobBy(), "Private": true})
	}
	if s.jobBy() == "" {
		again("Posting is paused for now. Please come back later.")
		return
	}
	if r.PostForm.Get("agree") == "" {
		again("Tick the box to say hotels may call you.")
		return
	}
	phone := mobile(p.Phone)
	switch {
	case len(p.Name) < 2:
		again("Write your name.")
		return
	case phone == "":
		again("Enter a Nigerian mobile number with 11 digits, like 0803 123 4567.")
		return
	case roleName(p.Role) == "":
		again("Choose the work you want.")
		return
	case !validState(p.State):
		again("Choose your state.")
		return
	case p.Town == "":
		again("Write your town.")
		return
	}
	email := ""
	if s.jobBy() == "email" {
		var ok bool
		if email, ok = cleanEmail(p.Email); !ok {
			again("That email address doesn’t look right. Check it and try again.")
			return
		}
	}
	p.Phone, p.Email = phone, email
	payload, _ := json.Marshal(p)
	token, err := s.sendJobCode(r, phone, email, "post", string(payload))
	if err != nil {
		again(err.Error())
		return
	}
	s.jobsRender(w, r, http.StatusOK, "Type the code we sent", map[string]any{"View": "code", "Token": token, "Masked": jobMasked(phone, email), "ByEmail": email != "", "Purpose": "post", "Private": true})
}

// sendJobCode makes a code, keeps its hash with what waits for it, and
// sends it to the email, or without one texts the phone. The token names the waiting row and is signed, so it can't be
// guessed.
func (s *Server) sendJobCode(r *http.Request, phone, email, purpose, payload string) (string, error) {
	ctx := r.Context()
	via, mailer := s.otpVia(), s.emailProvider()
	perIP := smsCodesPerIP
	if email != "" {
		perIP = emailCodesPerIP
	}
	if email == "" && via == nil || email != "" && !mailer.enabled() {
		return "", errors.New("Codes can't be sent right now. Please try again later.")
	}
	ip := s.clientIP(r)
	since := stamp(s.now().Add(-24 * time.Hour))
	var byWho, byIP int
	s.control.db.QueryRowContext(ctx, `SELECT count(case when phone=?1 AND ?1!='' OR email=?2 AND ?2!='' then 1 end),count(case when ip=?3 then 1 end) FROM job_codes WHERE created_at>?4`, phone, email, ip, since).Scan(&byWho, &byIP)
	if byWho >= jobCodesPerDay || byIP >= perIP || !s.formLimit.allow("jobcode|"+ip) {
		return "", errors.New("Too many codes today. Please try again tomorrow.")
	}
	n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
	code := fmt.Sprintf("%06d", n.Int64())
	now := s.now()
	res, err := s.control.db.ExecContext(ctx, `INSERT INTO job_codes(phone,email,purpose,code_hash,payload,ip,created_at,expires_at) VALUES(?,?,?,?,?,?,?,?)`,
		phone, email, purpose, s.jobHash(code), payload, ip, stamp(now), stamp(now.Add(jobCodeLifetime)))
	if err != nil {
		return "", err
	}
	id, _ := res.LastInsertId()
	what := "to post the work you want"
	if purpose == "remove" {
		what = "to remove your post"
	}
	if email != "" {
		body := "Your " + Brand() + " code is " + code + ", " + what + ".\n\nType it on the " + Brand() + " page you came from. It expires in 10 minutes.\n\nIf you didn't ask for this code, you can ignore this email."
		v := mailView{Subject: code + " is your " + Brand() + " code", Preheader: "It expires in 10 minutes.", Text: body, Code: code, From: Brand()}
		if err := s.track(0, "email", "job_otp", mailer.SendView(ctx, email, Brand(), v)); err != nil {
			s.log.Warn("job code email not sent", "why", mailWhy(err))
			var me *MailError
			if errors.As(err, &me) && me.Stage == "recipient" {
				return "", errors.New("That email address can’t receive mail. Check it and try again.")
			}
			return "", errors.New("We couldn't send the email. Please try again in a minute.")
		}
		return s.jobToken(id), nil
	}
	if s.track(0, "sms", "job_otp", via.Send(ctx, phone[1:], Brand()+" code: "+code+" "+what+". It expires in 10 min. If you didn't ask for it, ignore this.")) != nil {
		return "", errors.New("We couldn't send the SMS. Please try again in a minute.")
	}
	return s.jobToken(id), nil
}

func (s *Server) jobHash(v string) string {
	m := hmac.New(sha256.New, []byte(s.cfg.Secret))
	m.Write([]byte("jobs|" + v))
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) jobToken(id int64) string {
	n := strconv.FormatInt(id, 10)
	return n + "." + s.jobHash("token|" + n)[:24]
}

// jobCodeCheck finishes a post or a removal once the code is right.
func (s *Server) jobCodeCheck(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	r.ParseForm()
	token, code := r.PostForm.Get("token"), strings.TrimSpace(r.PostForm.Get("code"))
	var email string
	back := func(msg string, purpose string, masked string) {
		s.jobsRender(w, r, http.StatusBadRequest, "Type the code we sent", map[string]any{"View": "code", "Token": token, "Masked": masked, "ByEmail": email != "", "Purpose": purpose, "Error": msg, "Private": true})
	}
	n, sig, _ := strings.Cut(token, ".")
	id, _ := strconv.ParseInt(n, 10, 64)
	if id == 0 || !hmac.Equal([]byte(token), []byte(s.jobToken(id))) || sig == "" {
		http.Redirect(w, r, "/jobs/post", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	var phone, purpose, hash, payload, expires string
	var tries int
	var used bool
	if err := s.control.db.QueryRowContext(ctx, `SELECT phone,email,purpose,code_hash,payload,tries,used,expires_at FROM job_codes WHERE id=?`, id).Scan(&phone, &email, &purpose, &hash, &payload, &tries, &used, &expires); err != nil {
		http.Redirect(w, r, "/jobs/post", http.StatusSeeOther)
		return
	}
	masked := jobMasked(phone, email)
	switch {
	case used:
		back("That code was already used. Start again.", purpose, masked)
		return
	case expires < stamp(s.now()) || tries >= jobCodeTries:
		back("That code has expired. Start again to get a new one.", purpose, masked)
		return
	}
	if !hmac.Equal([]byte(hash), []byte(s.jobHash(code))) {
		s.control.db.ExecContext(ctx, `UPDATE job_codes SET tries=tries+1 WHERE id=?`, id)
		back("That code isn't right. Check the message and try again.", purpose, masked)
		return
	}
	if res, err := s.control.db.ExecContext(ctx, `UPDATE job_codes SET used=1 WHERE id=? AND used=0`, id); err != nil {
		s.writeErr(w, err)
		return
	} else if k, _ := res.RowsAffected(); k == 0 {
		back("That code was already used. Start again.", purpose, masked)
		return
	}
	now := stamp(s.now())
	switch purpose {
	case "post":
		var p seekerPost
		json.Unmarshal([]byte(payload), &p)
		until := s.now().In(lagos()).AddDate(0, 0, seekerDays).Format("2006-01-02")
		if c := s.jobSettings(ctx); !c.Show || !c.People { // switched off while they looked for the code
			s.jobsRender(w, r, http.StatusForbidden, "Posting is paused", map[string]any{"View": "done", "Text": "Posting is paused for now. Please come back later.", "Private": true})
			return
		}
		id, held, why, err := s.saveSeeker(ctx, p, phone, email, until, now)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		if why != "" {
			s.jobsRender(w, r, http.StatusForbidden, "Your post can't be shown", map[string]any{"View": "done", "Text": why, "Private": true})
			return
		}
		s.did(r, "Posted work wanted", roleName(p.Role), 0)
		s.jobsRender(w, r, http.StatusOK, "Your post is up", map[string]any{"View": "done", "Posted": true, "Held": held, "Until": until, "P": p, "RoleName": strings.ToLower(roleName(p.Role)), "Private": true,
			"Offer": s.jobOffer(s.jobSettings(ctx)), "Token": s.boostToken(id)})
	case "remove":
		// Whoever has the phone may remove its post, however it was made; whoever
		// has the email, only the post made with it.
		mine, who := "phone=?", phone
		if email != "" {
			mine, who = "email=?", email
		}
		s.control.db.ExecContext(ctx, `DELETE FROM job_seekers WHERE `+mine+` AND removed_by=''`, who)
		// One taken down by an admin keeps only its phone and email, so it can't come back.
		s.control.db.ExecContext(ctx, `UPDATE job_seekers SET name='',details='' WHERE `+mine, who)
		s.jobsRender(w, r, http.StatusOK, "Your post is removed", map[string]any{"View": "done", "Text": "Your post and phone number are gone from " + Brand() + ".", "Private": true})
	}
}

// saveSeeker puts up a post, or says why it can't be shown. A phone checked by
// SMS is its owner's, so it takes over any post with that number. A post made
// by email has a number nobody checked: it can't touch a post of someone else
// with the same number (T151). One post for each phone and each email.
func (s *Server) saveSeeker(ctx context.Context, p seekerPost, phone, email, until, now string) (id int64, held bool, why string, err error) {
	look, _, whyHeld := s.scanArgs("", p.Details, 0, false)
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, "", err
	}
	defer tx.Rollback()
	var down, others int
	if err := tx.QueryRowContext(ctx, `SELECT count(case when removed_by!='' then 1 end),count(case when phone=?1 AND email!=?2 then 1 end) FROM job_seekers WHERE phone=?1 OR (email=?2 AND ?2!='')`, phone, email).Scan(&down, &others); err != nil {
		return 0, false, "", err
	}
	switch {
	case down > 0: // taken down by an admin: it stays down
		return 0, false, "A post with this phone or email was taken down. If you think this is a mistake, contact us.", nil
	case email != "" && others > 0:
		return 0, false, "There is already a post with this phone number, made another way. If the number is yours, contact us.", nil
	}
	// The person's own post keeps its number, and with it any reports and any
	// promotion they paid for. One made by somebody else with this phone goes.
	err = tx.QueryRowContext(ctx, `SELECT id FROM job_seekers WHERE phone=?1 AND email=?2 OR email=?2 AND ?2!='' LIMIT 1`, phone, email).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, false, "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM job_seekers WHERE (phone=?1 OR (email=?2 AND ?2!='')) AND id!=?3`, phone, email, id); err != nil {
		return 0, false, "", err
	}
	if id == 0 {
		res, err := tx.ExecContext(ctx, `INSERT INTO job_seekers(name,phone,email,role,state,town,expires_on,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?)`, p.Name, phone, email, p.Role, p.State, p.Town, until, now, now)
		if err != nil {
			return 0, false, "", err
		}
		id, _ = res.LastInsertId()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE job_seekers SET name=?,phone=?,role=?,state=?,town=?,details=?,expires_on=?,updated_at=?,`+scanSQL+` WHERE id=?`,
		append(append([]any{p.Name, phone, p.Role, p.State, p.Town, p.Details, until, now}, look...), id)...); err != nil {
		return 0, false, "", err
	}
	var hold string
	if err := tx.QueryRowContext(ctx, `SELECT hold FROM job_seekers WHERE id=?`, id).Scan(&hold); err != nil {
		return 0, false, "", err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, "", err
	}
	if hold == "scan" {
		s.jobAlert(ctx, "A job seeker's post waits for you", p.Name+", "+p.Town+"\n"+whyHeld+"\nIt is hidden until you decide.")
	}
	return id, hold != "", "", nil
}

func (s *Server) jobRemoveForm(w http.ResponseWriter, r *http.Request) {
	s.jobsRender(w, r, http.StatusOK, "Remove your post", map[string]any{"View": "remove", "By": s.removeBy(), "NoIndex": true})
}

func (s *Server) jobRemoveStart(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	r.ParseForm()
	again := func(msg string) {
		s.jobsRender(w, r, http.StatusBadRequest, "Remove your post", map[string]any{"View": "remove", "By": s.removeBy(), "Error": msg, "Private": true})
	}
	var phone, email, none string
	var n int
	if s.removeBy() == "email" {
		var ok bool
		if email, ok = cleanEmail(r.PostForm.Get("email")); !ok {
			again("Enter the email you posted with.")
			return
		}
		none = "There is no post with that email."
	} else if phone = mobile(r.PostForm.Get("phone")); phone == "" {
		again("Enter the mobile number you posted with.")
		return
	} else {
		none = "There is no post with that number."
	}
	s.control.db.QueryRowContext(r.Context(), `SELECT count(*) FROM job_seekers WHERE phone=?1 AND ?1!='' OR email=?2 AND ?2!=''`, phone, email).Scan(&n)
	if n == 0 {
		again(none)
		return
	}
	token, err := s.sendJobCode(r, phone, email, "remove", "")
	if err != nil {
		again(err.Error())
		return
	}
	s.jobsRender(w, r, http.StatusOK, "Type the code we sent", map[string]any{"View": "code", "Token": token, "Masked": jobMasked(phone, email), "ByEmail": email != "", "Purpose": "remove", "Private": true})
}

// jobStats are the real counts the jobs pages show at the top.
type jobStats struct{ Jobs, Hotels, People int }

func (s *Server) jobStats(ctx context.Context) jobStats {
	var st jobStats
	s.jobRow(ctx, `SELECT count(*),count(DISTINCT a.tenant_id) FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE `+liveJob, vals{"today": s.today()}).Scan(&st.Jobs, &st.Hotels)
	s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM job_seekers WHERE removed_reason='' AND hold='' AND expires_on>=?`, s.today()).Scan(&st.People)
	return st
}

// jobsRender shows a jobs page in the platform's look.
func (s *Server) jobsRender(w http.ResponseWriter, r *http.Request, status int, title string, d map[string]any) {
	d["Tile"] = platformPolicy(w) // the platform's own script (menu, install) may run, as on every ghms.ng page
	d["Title"], d["Path"] = title, r.URL.Path
	d["Roles"], d["Kinds"], d["States"], d["Reasons"] = jobRoles, jobKinds, guide.States, jobReasons
	d["Set"] = s.jobSettings(r.Context())
	if v := d["View"]; v == "jobs" || v == "people" || v == "post" {
		d["Stats"] = s.jobStats(r.Context())
	}
	if d["Desc"] == nil {
		d["Desc"] = "Hotel jobs across Nigeria, and people looking for hotel work."
	}
	if status != http.StatusOK {
		d["Private"] = true
	}
	if d["Private"] != nil {
		d["NoIndex"] = true
	}
	if status == http.StatusOK && d["Private"] == nil {
		s.visited(r, "Jobs: "+fmt.Sprint(d["View"]))
	}
	s.dress(w, r, d)
	var page strings.Builder
	if err := platformPages.ExecuteTemplate(&page, "jobs.html", d); err != nil {
		s.writeErr(w, err)
		return
	}
	if d["Private"] != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		w.Write([]byte(page.String()))
		return
	}
	sendPage(w, r, []byte(page.String()))
}

// ---- tidying ----

// sweepJobs deletes what is no longer needed: job seekers' posts after
// their last day, applications after six months, used or old codes. It
// runs with the hourly jobs.
func (s *Server) sweepJobs(ctx context.Context) {
	db := s.control.db
	s.scanOld(ctx)
	today := s.today()
	db.ExecContext(ctx, `DELETE FROM job_seekers WHERE expires_on<? AND removed_by=''`, today)
	db.ExecContext(ctx, `DELETE FROM job_applications WHERE created_at<?`, stamp(s.now().AddDate(0, 0, -keepAppsDays)))
	db.ExecContext(ctx, `DELETE FROM job_boosts WHERE status='pending' AND created_at<?`, stamp(s.now().AddDate(0, 0, -30))) // never paid
	db.ExecContext(ctx, `DELETE FROM job_reports WHERE created_at<?`, stamp(s.now().AddDate(-1, 0, 0)))
	db.ExecContext(ctx, `DELETE FROM job_codes WHERE created_at<?`, stamp(s.now().Add(-48*time.Hour)))
}
