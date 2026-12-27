package cloud

// Looking after the jobs pages (T152): the owner's switches, reports from
// people and hotels, posts that wait for a person, paid promotion, and what
// people want against what hotels offer.

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
	"hms/internal/hotel"
)

// ---- the switches ----

type jobSettings struct {
	Show       bool   `json:"show"`
	People     bool   `json:"people"`
	Ads        bool   `json:"ads"`
	SMS        bool   `json:"sms"`
	Email      bool   `json:"email"`
	Promote    bool   `json:"promote"`
	PriceKobo  int64  `json:"price_kobo"`
	Days       int    `json:"days"`
	HideAfter  int    `json:"hide_after"`
	AlertEmail string `json:"alert_email"`
	UpdatedAt  string `json:"updated_at"`
	UpdatedBy  string `json:"updated_by"`
}

func (s *Server) jobSettings(ctx context.Context) jobSettings {
	c := jobSettings{Show: true, People: true, Ads: true, SMS: true, Email: true, PriceKobo: 1000_00, Days: 7, HideAfter: 3}
	if err := s.control.db.QueryRowContext(ctx, `SELECT show_on,people_on,ads_on,sms_on,email_on,promote_on,price_kobo,days,hide_after,alert_email,updated_at,updated_by FROM job_settings WHERE id=1`).
		Scan(&c.Show, &c.People, &c.Ads, &c.SMS, &c.Email, &c.Promote, &c.PriceKobo, &c.Days, &c.HideAfter, &c.AlertEmail, &c.UpdatedAt, &c.UpdatedBy); err != nil {
		s.log.Error("job settings", "err", err)
	}
	return c
}

// jobOffer is what promotion costs, or nil when it can't be bought.
func (s *Server) jobOffer(c jobSettings) map[string]any {
	if !c.Show || !c.Promote || c.PriceKobo <= 0 || !s.cfg.Paystack.enabled() {
		return nil
	}
	return map[string]any{"price_kobo": c.PriceKobo, "days": c.Days, "price": Naira(c.PriceKobo)}
}

func (s *Server) adminJobSettings(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	if r.Method == http.MethodPost {
		var in jobSettings
		if err := readJSON(w, r, &in, 4<<10); err != nil {
			s.writeErr(w, err)
			return
		}
		in.AlertEmail = strings.TrimSpace(in.AlertEmail)
		if in.AlertEmail != "" {
			var ok bool
			if in.AlertEmail, ok = cleanEmail(in.AlertEmail); !ok {
				s.writeErr(w, bad("check the email address for alerts"))
				return
			}
		}
		switch {
		case in.PriceKobo < 100_00 || in.PriceKobo > 100_000_00 || in.PriceKobo%100 != 0:
			s.writeErr(w, bad("choose a price from ₦100 to ₦100,000, in whole naira"))
			return
		case in.Days < 1 || in.Days > 60:
			s.writeErr(w, bad("choose from 1 to 60 days"))
			return
		case in.HideAfter < 0 || in.HideAfter > 50:
			s.writeErr(w, bad("choose from 0 to 50 reports"))
			return
		}
		if _, err := s.control.db.ExecContext(ctx, `UPDATE job_settings SET show_on=?,people_on=?,ads_on=?,sms_on=?,email_on=?,promote_on=?,price_kobo=?,days=?,hide_after=?,alert_email=?,updated_at=?,updated_by=? WHERE id=1`,
			in.Show, in.People, in.Ads, in.SMS, in.Email, in.Promote, in.PriceKobo, in.Days, in.HideAfter, in.AlertEmail, stamp(s.now()), a.Email); err != nil {
			s.writeErr(w, err)
			return
		}
		what := fmt.Sprintf("pages=%s people=%s hotels=%s sms=%s email=%s promote=%s price=%s days=%d hide_after=%d", onOff(in.Show), onOff(in.People), onOff(in.Ads), onOff(in.SMS), onOff(in.Email), onOff(in.Promote), Naira(in.PriceKobo), in.Days, in.HideAfter)
		if err := s.control.RecordAdmin(ctx, a, "job_settings", 0, what); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"set": s.jobSettings(ctx), "sms_ready": s.otpVia() != nil, "email_ready": s.emailProvider().enabled(),
		"pay_ready": s.cfg.Paystack.enabled(), "chat_ready": s.bot().enabled() && s.bot().chat != ""})
}

// jobsClosed answers for the whole jobs section while it is switched off.
func (s *Server) jobsClosed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.jobSettings(r.Context()).Show {
			s.jobsRender(w, r, http.StatusServiceUnavailable, "Hotel jobs are closed for now", map[string]any{"View": "done",
				"Text": "We have paused the jobs pages. Please come back later. Did you post the work you want? You can still remove your post at " + Brand() + "/jobs/remove."})
			return
		}
		next(w, r)
	}
}

// ---- alerts ----

// jobAlert tells the platform's people, by Telegram and by email, whichever
// is set up. It never keeps the visitor waiting.
func (s *Server) jobAlert(ctx context.Context, subject, text string) {
	s.jobAlertTo(ctx, subject, text, "/admin/#/jobs")
}

func (s *Server) jobAlertTo(ctx context.Context, subject, text, screen string) {
	to, mailer := s.jobSettings(ctx).AlertEmail, s.emailProvider()
	chat := s.bot().enabled() && s.bot().chat != ""
	if !chat && (to == "" || !mailer.enabled()) || !s.formLimit.allow("jobalert") {
		return
	}
	text += "\n\nLook at it in the console: " + s.cfg.PublicURL + screen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if chat {
			s.notifyPlatform(ctx, subject+"\n"+text)
		}
		if to != "" && mailer.enabled() {
			if err := s.track(0, "email", "job_alert", mailer.SendView(ctx, to, Brand(), mailView{Subject: subject, Text: text, From: Brand()})); err != nil {
				s.log.Warn("job alert not sent", "why", mailWhy(err))
			}
		}
	}()
}

// ---- one post, an advert or a person ----

var jobTables = map[string]string{"ad": "job_ads", "person": "job_seekers"}

// jobPost is what looking after a post needs to know about it.
type jobPost struct {
	Kind, What, Hold, Removed, BoostedUntil, Email string
	ID, Tenant                                     int64
	Live                                           bool
	LastDay                                        string
	Text                                           string
}

func (s *Server) jobPost(ctx context.Context, kind string, id int64) (jobPost, error) {
	p := jobPost{Kind: kind, ID: id}
	var err error
	switch kind {
	case "ad":
		v := vals{}.with("today", s.today()).with("id", id)
		err = s.jobRow(ctx, `SELECT a.title||' at '||t.name||', '||a.town,a.hold,a.removed_by,a.boosted_until,a.tenant_id,a.closes_on,a.title||char(10)||a.details,`+liveJob+` FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id WHERE a.id=@id`, v).
			Scan(&p.What, &p.Hold, &p.Removed, &p.BoostedUntil, &p.Tenant, &p.LastDay, &p.Text, &p.Live)
	case "person":
		err = s.control.db.QueryRowContext(ctx, `SELECT name||', '||role||', '||town,hold,removed_by,boosted_until,expires_on,email,details,removed_reason='' AND hold='' AND expires_on>=? FROM job_seekers WHERE id=?`, s.today(), id).
			Scan(&p.What, &p.Hold, &p.Removed, &p.BoostedUntil, &p.LastDay, &p.Email, &p.Text, &p.Live)
	default:
		err = sql.ErrNoRows
	}
	return p, err
}

// scanSQL sets a post's first look while it is saved. A post held after
// reports stays held whatever its new words are; one held for its words shows
// again when they change, or when a person has said these words are fine.
const scanSQL = `scan=?,scan_why=?,hold=CASE WHEN hold='reports' THEN hold WHEN ?='hold' AND cleared!=? THEN 'scan' ELSE '' END`

func (s *Server) scanArgs(title, details string, pay int64, manager bool) (args []any, held bool, why string) {
	verdict, list := scanPost(title, details, pay, manager)
	why = strings.Join(list, "; ")
	return []any{verdict, why, verdict, s.jobHash("text|" + title + "\n" + details)}, verdict == "hold", why
}

// scanOld gives posts from before T152 their first look. They are showing
// already, so none is hidden for it: at worst a person is asked to look.
func (s *Server) scanOld(ctx context.Context) {
	type post struct {
		id             int64
		title, details string
	}
	for kind, title := range map[string]string{"ad": "title", "person": "''"} {
		rows, err := s.control.db.QueryContext(ctx, `SELECT id,`+title+`,details FROM `+jobTables[kind]+` WHERE scan='' LIMIT 500`)
		if err != nil {
			s.log.Error("first look at old job posts", "err", err)
			return
		}
		var list []post
		for rows.Next() {
			var p post
			if rows.Scan(&p.id, &p.title, &p.details) == nil {
				list = append(list, p)
			}
		}
		rows.Close()
		for _, p := range list {
			verdict, why := scanPost(p.title, p.details, 0, false)
			if verdict == "hold" {
				verdict = "check"
			}
			s.control.db.ExecContext(ctx, `UPDATE `+jobTables[kind]+` SET scan=?,scan_why=? WHERE id=? AND scan=''`, verdict, strings.Join(why, "; "), p.id)
		}
	}
}

// ---- reports ----

type jobReason struct {
	Key, Text string
	Serious   bool
}

var jobReasons = []jobReason{
	{"money", "It asks for money", true},
	{"fake", "It isn’t real, or it’s a scam", true},
	{"abuse", "Abuse, sex or threats", true},
	{"other_person", "These are somebody else’s details", true},
	{"filled", "The work is taken already", false},
	{"other", "Something else", false},
}

func jobReasonOf(k string) (jobReason, bool) {
	for _, r := range jobReasons {
		if r.Key == k {
			return r, true
		}
	}
	return jobReason{}, false
}

// reportJob keeps what somebody says is wrong with a post. One person counts
// once. When enough different people report something serious, the post stops
// showing until a person of the platform has looked.
func (s *Server) reportJob(ctx context.Context, kind string, id int64, why, note, reporter string) error {
	reason, ok := jobReasonOf(why)
	note = clip(strings.TrimSpace(note), 500)
	switch {
	case !ok:
		return bad("Choose what is wrong")
	case why == "other" && note == "":
		return bad("Write a few words about what is wrong")
	}
	p, err := s.jobPost(ctx, kind, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !p.Live {
		return bad("That post isn’t showing any more. Thank you for telling us")
	}
	if err != nil {
		return err
	}
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO job_reports(kind,post_id,why,note,reporter,created_at) VALUES(?,?,?,?,?,?)`, kind, id, why, note, s.jobHash("report|" + reporter)[:32], stamp(s.now()))
	if err != nil {
		return err
	}
	fresh, _ := res.RowsAffected()
	var all, serious int
	if err := tx.QueryRowContext(ctx, `SELECT count(*),count(case when why IN ('money','fake','abuse','other_person') then 1 end) FROM job_reports WHERE kind=? AND post_id=? AND status='open'`, kind, id).Scan(&all, &serious); err != nil {
		return err
	}
	hidden := false
	if limit := s.hideAfter(ctx, tx); fresh > 0 && limit > 0 && serious >= limit {
		if _, err := tx.ExecContext(ctx, `UPDATE `+jobTables[kind]+` SET hold='reports' WHERE id=?`, id); err != nil {
			return err
		}
		hidden = true
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	switch {
	case hidden:
		s.jobAlert(ctx, "A job post was hidden after "+strconv.Itoa(serious)+" reports", p.What+"\nIt stays hidden until you decide.")
	case fresh > 0 && (all == 1 || reason.Serious && serious == 1):
		s.jobAlert(ctx, "A job post was reported", p.What+"\n"+reason.Text+". "+note)
	}
	return nil
}

func (s *Server) hideAfter(ctx context.Context, tx *sql.Tx) (n int) {
	tx.QueryRowContext(ctx, `SELECT hide_after FROM job_settings WHERE id=1`).Scan(&n)
	return n
}

func (s *Server) jobReport(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	r.ParseForm()
	if !s.limiter.allow("jobreport|" + s.clientIP(r)) {
		http.Error(w, "Too many requests. Please wait a minute.", http.StatusTooManyRequests)
		return
	}
	id, _ := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	err := s.reportJob(r.Context(), r.PostForm.Get("kind"), id, r.PostForm.Get("why"), r.PostForm.Get("note"), s.clientIP(r))
	if err != nil {
		var b *hotel.Error
		if !errors.As(err, &b) {
			s.writeErr(w, err)
			return
		}
		s.jobsRender(w, r, http.StatusBadRequest, "Not sent", map[string]any{"View": "done", "Text": err.Error() + "."})
		return
	}
	s.jobsRender(w, r, http.StatusOK, "Thank you", map[string]any{"View": "done", "Private": true, "Text": "A person will look at it. If you already paid somebody, tell your bank and the police now. Never send money to get a job."})
}

// ownerReportPerson is a hotel telling us about somebody it called.
func (s *Server) ownerReportPerson(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct{ Why, Note string }
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.reportJob(r.Context(), "person", id, in.Why, in.Note, "hotel "+strconv.FormatInt(t.ID, 10)); err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"sent": true})
}

// ---- the console's queue ----

// jobQueueSQL lists posts a person should look at: held ones, reported ones,
// and those the first look wasn't sure about.
const jobQueueSQL = `SELECT 'ad' kind,a.id,a.title||' · '||t.name title,a.role,a.town||', '||a.state place,a.details,a.phone,a.hold,a.scan,a.scan_why,a.updated_at at,a.boosted_until,
  (SELECT count(*) FROM job_reports r WHERE r.kind='ad' AND r.post_id=a.id AND r.status='open') reports
  FROM job_ads a JOIN tenants t ON t.id=a.tenant_id WHERE a.removed_by='' AND a.closes_on>=@today AND a.open=1
 UNION ALL SELECT 'person',p.id,p.name,p.role,p.town||', '||p.state,p.details,p.phone,p.hold,p.scan,p.scan_why,p.updated_at,p.boosted_until,
  (SELECT count(*) FROM job_reports r WHERE r.kind='person' AND r.post_id=p.id AND r.status='open')
  FROM job_seekers p WHERE p.removed_by='' AND p.expires_on>=@today`

const jobQueueWhere = `hold!='' OR scan='check' OR reports>0`

// jobsToLookAt is the count beside Hotel jobs in the console's menu.
func (s *Server) jobsToLookAt(ctx context.Context) (n int) {
	s.jobRow(ctx, `SELECT count(*) FROM (`+jobQueueSQL+`) WHERE `+jobQueueWhere, vals{"today": s.today()}).Scan(&n)
	return n
}

func (s *Server) adminJobQueue(w http.ResponseWriter, r *http.Request, a Admin) {
	page, size := paging(r.URL.Query(), 20)
	res, err := s.pageRows(r.Context(), `*`, `(`+jobQueueSQL+`)`, jobQueueWhere, `hold!='' DESC,reports DESC,at DESC,kind,id`, vals{"today": s.today()}, page, size)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	for _, x := range res["rows"].([]map[string]any) {
		id, _ := x["id"].(int64)
		kind, _ := x["kind"].(string)
		x["role"] = roleName(fmt.Sprint(x["role"]))
		said := []map[string]string{}
		rows, err := s.control.db.QueryContext(r.Context(), `SELECT why,note,created_at FROM job_reports WHERE kind=? AND post_id=? AND status='open' ORDER BY id DESC LIMIT 10`, kind, id)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		for rows.Next() {
			var why, note, at string
			if rows.Scan(&why, &note, &at) == nil {
				reason, _ := jobReasonOf(why)
				said = append(said, map[string]string{"why": reason.Text, "note": note, "at": at})
			}
		}
		rows.Close()
		x["said"] = said
	}
	writeJSON(w, http.StatusOK, res)
}

// adminClearJob says a post is fine: it shows again, and isn't held again for
// the same words. Taking down is adminRemoveJobPost.
func (s *Server) adminClearJob(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct {
		Kind string
		ID   int64
	}
	if err := readJSON(w, r, &in, 4<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	ctx := r.Context()
	p, err := s.jobPost(ctx, in.Kind, in.ID)
	if errors.Is(err, sql.ErrNoRows) || err == nil && p.Removed != "" {
		s.writeErr(w, bad("that post is gone"))
		return
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	text := p.Text
	if in.Kind == "person" {
		text = "\n" + text
	}
	now := stamp(s.now())
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, `UPDATE `+jobTables[in.Kind]+` SET hold='',scan='ok',cleared=?,cleared_at=? WHERE id=?`, s.jobHash("text|"+text), now, in.ID)
	}
	if err == nil {
		_, err = tx.ExecContext(ctx, `UPDATE job_reports SET status='fine',decided_by=?,decided_at=? WHERE kind=? AND post_id=? AND status='open'`, a.Email, now, in.Kind, in.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		err = s.control.RecordAdmin(ctx, a, "job_post_fine", p.Tenant, p.What)
	}
	s.done(w, err)
}

// ---- promotion ----

const boostRef = "boost-"

// boostToken lets the person who has just posted promote that post, for a day.
func (s *Server) boostToken(id int64) string {
	v := strconv.FormatInt(id, 10) + "." + strconv.FormatInt(s.now().Add(24*time.Hour).Unix(), 10)
	return v + "." + s.jobHash("boost|" + v)[:32]
}

func (s *Server) boostTokenID(token string) int64 {
	i := strings.LastIndexByte(token, '.')
	if i < 0 || !hmac.Equal([]byte(token[i+1:]), []byte(s.jobHash("boost|" + token[:i])[:32])) {
		return 0
	}
	a, b, _ := strings.Cut(token[:i], ".")
	id, _ := strconv.ParseInt(a, 10, 64)
	if until, _ := strconv.ParseInt(b, 10, 64); until < s.now().Unix() {
		return 0
	}
	return id
}

// startBoost opens a Paystack page to pay for promoting a post. amount is
// the price the person saw.
func (s *Server) startBoost(ctx context.Context, kind string, id, amount int64) (string, error) {
	c := s.jobSettings(ctx)
	if s.jobOffer(c) == nil {
		return "", bad("Promotion isn’t available right now")
	}
	if amount != c.PriceKobo {
		return "", bad("The price has changed to %s. Go back, reload the page and try again", Naira(c.PriceKobo))
	}
	p, err := s.jobPost(ctx, kind, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !p.Live {
		return "", bad("Only a post that is showing can be promoted")
	}
	if err != nil {
		return "", err
	}
	from := s.now()
	if t, err := time.Parse(time.RFC3339, p.BoostedUntil); err == nil && t.After(from) {
		from = t
	}
	if from.AddDate(0, 0, c.Days-1).In(lagos()).Format("2006-01-02") > p.LastDay {
		return "", bad("This post ends on %s, before the %d days are over. Give it a later last day first", day(p.LastDay), c.Days)
	}
	email := p.Email
	if kind == "ad" {
		email, err = s.checkoutEmail(ctx, p.Tenant)
	} else if email == "" {
		email = fmt.Sprintf("jobs+%d@%s", id, Brand())
	}
	if err != nil {
		return "", err
	}
	ref := boostRef + strings.ReplaceAll(auth.RandomToken(16), "_", "-")
	if _, err := s.control.db.ExecContext(ctx, `INSERT INTO job_boosts(kind,post_id,what,ref,amount_kobo,days,created_at) VALUES(?,?,?,?,?,?,?)`, kind, id, p.What, ref, c.PriceKobo, c.Days, stamp(s.now())); err != nil {
		return "", err
	}
	u, err := s.cfg.Paystack.Initialize(ctx, email, c.PriceKobo, ref, s.cfg.PublicURL+"/jobs/paid", "", map[string]any{"kind": "job_boost"})
	if err != nil {
		s.log.Error("job promotion checkout", "err", err)
		return "", bad("We couldn’t open the payment page. Nothing was charged. Try again in a minute")
	}
	return u, nil
}

// boostPaid puts a paid promotion to work, once. When the post can't show or
// the amount is wrong, it is kept for a person, who can give the money back.
func (s *Server) boostPaid(ctx context.Context, ref string, amount int64) error {
	tx, err := s.control.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, price int64
	var kind, what string
	var days int
	err = tx.QueryRowContext(ctx, `SELECT kind,post_id,what,amount_kobo,days FROM job_boosts WHERE ref=? AND status='pending'`, ref).Scan(&kind, &id, &what, &price, &days)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // settled already, or not ours
	}
	if err != nil {
		return err
	}
	now := s.now()
	status, why, until := "paid", "", ""
	var hold, removed, boosted string
	err = tx.QueryRowContext(ctx, `SELECT hold,removed_by,boosted_until FROM `+jobTables[kind]+` WHERE id=?`, id).Scan(&hold, &removed, &boosted)
	switch {
	case err != nil && !errors.Is(err, sql.ErrNoRows):
		return err
	case err != nil:
		why = "The post is gone"
	case removed != "":
		why = "The post was taken down"
	case hold != "":
		why = "The post is hidden until a person looks"
	case amount != price:
		why = "Paid " + Naira(amount) + ", not " + Naira(price)
	}
	if why != "" {
		status = "review"
	} else {
		from := now
		if t, e := time.Parse(time.RFC3339, boosted); e == nil && t.After(from) {
			from = t
		}
		until = stamp(from.Add(time.Duration(days) * 24 * time.Hour))
		if _, err := tx.ExecContext(ctx, `UPDATE `+jobTables[kind]+` SET boosted_until=? WHERE id=?`, until, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE job_boosts SET status=?,why=?,paid_kobo=?,paid_at=?,ends_at=? WHERE ref=?`, status, why, amount, stamp(now), until, ref); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if status == "review" {
		s.jobAlert(ctx, "A paid job promotion needs you", what+"\n"+why+". It may need a refund.")
	}
	return nil
}

// jobBoostStart is the button on "Your post is up". The payment page opens
// from a link, because this site's forms may only be sent to itself.
func (s *Server) jobBoostStart(w http.ResponseWriter, r *http.Request) {
	if !s.sameSite(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	r.ParseForm()
	say := func(msg string) {
		s.jobsRender(w, r, http.StatusBadRequest, "Your post is still up", map[string]any{"View": "done", "Text": msg})
	}
	if !s.limiter.allow("jobboost|" + s.clientIP(r)) {
		say("Too many tries. Wait a minute, then try again.")
		return
	}
	id := s.boostTokenID(r.PostForm.Get("token"))
	if id == 0 {
		say("This page is too old to promote from. Post again with the same details, then promote it.")
		return
	}
	amount, _ := strconv.ParseInt(r.PostForm.Get("amount"), 10, 64)
	u, err := s.startBoost(r.Context(), "person", id, amount)
	var b *hotel.Error
	if errors.As(err, &b) {
		say(err.Error() + ".")
		return
	}
	if err != nil {
		s.writeErr(w, err)
		return
	}
	s.jobsRender(w, r, http.StatusOK, "Pay to be seen first", map[string]any{"View": "pay", "PayURL": u, "Offer": s.jobOffer(s.jobSettings(r.Context())), "Private": true})
}

// jobPaidPage is where Paystack sends people back to. It asks Paystack
// itself, so a promotion works even if the notice hasn't come yet.
func (s *Server) jobPaidPage(w http.ResponseWriter, r *http.Request) {
	ctx, ref := r.Context(), r.URL.Query().Get("reference")
	status, ends, kind := "", "", ""
	read := func() {
		s.control.db.QueryRowContext(ctx, `SELECT status,ends_at,kind FROM job_boosts WHERE ref=?`, ref).Scan(&status, &ends, &kind)
	}
	if strings.HasPrefix(ref, boostRef) {
		read()
	}
	if status == "pending" && s.cfg.Paystack.enabled() && s.limiter.allow("jobpaid|"+s.clientIP(r)) {
		if c, err := s.cfg.Paystack.verifyBooking(ctx, ref); err == nil && c.Status == "success" && c.Reference == ref && c.Currency == "NGN" {
			if err := s.boostPaid(ctx, ref, c.Amount); err != nil {
				s.log.Error("job promotion", "err", err)
			}
			read()
		}
	}
	d := map[string]any{"View": "done", "Private": true, "Back": kind == "ad"}
	title := "Payment not found"
	switch status {
	case "paid":
		title, d["Text"] = "You’re at the top", "Your post is shown first until "+day(ends)+". Thank you."
	case "review":
		title, d["Text"] = "We have your payment", "Something needs a person’s look before your post can go to the top. We have been told, and will put it right or give the money back."
	case "pending":
		title, d["Text"] = "Payment not finished", "We haven’t seen your payment yet. If you paid, it can take a few minutes: reload this page. Your post stays up either way."
	default:
		d["Text"] = "We don’t know this payment. If you paid, contact us."
	}
	s.jobsRender(w, r, http.StatusOK, title, d)
}

func (s *Server) ownerPromoteJob(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		Amount int64 `json:"amount_kobo"`
	}
	if err := readJSON(w, r, &in, 1<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if _, err := s.hotelJob(r.Context(), t.ID, id); err != nil {
		s.writeErr(w, err)
		return
	}
	u, err := s.startBoost(r.Context(), "ad", id, in.Amount)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": u})
}

// adminBoostSettled writes down that a promotion needing a person was paid
// back. The money itself goes back from the Paystack dashboard.
func (s *Server) adminBoostSettled(w http.ResponseWriter, r *http.Request, a Admin) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := s.control.db.ExecContext(r.Context(), `UPDATE job_boosts SET status='refunded' WHERE id=? AND status='review'`, id)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 0 {
			err = bad("this one doesn't wait for a refund")
		}
	}
	if err == nil {
		err = s.control.RecordAdmin(r.Context(), a, "job_boost_refunded", 0, "promotion "+strconv.FormatInt(id, 10))
	}
	s.done(w, err)
}

// ---- what people want, and what hotels offer ----

func (s *Server) adminJobInsights(w http.ResponseWriter, r *http.Request, a Admin) {
	ctx := r.Context()
	v := vals{"today": s.today(), "month": stamp(s.now().AddDate(0, 0, -30))}
	out := map[string]any{}
	for name, q := range map[string]string{
		"roles": `SELECT role "key",sum(wants) wants,sum(offers) offers FROM (SELECT role,1 wants,0 offers FROM job_seekers WHERE removed_by='' AND hold='' AND expires_on>=@today
		  UNION ALL SELECT role,0,1 FROM job_ads WHERE removed_by='' AND hold='' AND open=1 AND closes_on>=@today) GROUP BY role ORDER BY wants+offers DESC,role`,
		"states": `SELECT state "key",sum(wants) wants,sum(offers) offers FROM (SELECT state,1 wants,0 offers FROM job_seekers WHERE removed_by='' AND hold='' AND expires_on>=@today
		  UNION ALL SELECT state,0,1 FROM job_ads WHERE removed_by='' AND hold='' AND open=1 AND closes_on>=@today) GROUP BY state ORDER BY wants+offers DESC,state LIMIT 40`,
		"scans":   `SELECT kind,CASE scan WHEN '' THEN 'old' ELSE scan END scan,count(*) n FROM (SELECT 'ad' kind,scan FROM job_ads WHERE removed_by='' AND open=1 AND closes_on>=@today UNION ALL SELECT 'person',scan FROM job_seekers WHERE removed_by='' AND expires_on>=@today) GROUP BY 1,2`,
		"reports": `SELECT why "key",count(*) n FROM job_reports WHERE created_at>=@month GROUP BY why ORDER BY n DESC`,
		"totals": `SELECT (SELECT count(*) FROM job_seekers WHERE created_at>=@month) people_month,(SELECT count(*) FROM job_ads WHERE created_at>=@month) ads_month,(SELECT count(*) FROM job_applications WHERE created_at>=@month) applied_month,
		  (SELECT count(*) FROM job_boosts WHERE status='paid' AND paid_at>=@month) boosts_month,(SELECT coalesce(sum(paid_kobo),0) FROM job_boosts WHERE status='paid' AND paid_at>=@month) boosts_kobo`,
	} {
		use := vals{}
		for k, x := range v {
			if strings.Contains(q, "@"+k) {
				use[k] = x
			}
		}
		rows, err := s.rowsOf(ctx, q, use)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		list, err := anyRows(rows)
		rows.Close()
		if err != nil {
			s.writeErr(w, err)
			return
		}
		for _, x := range list {
			k, _ := x["key"].(string)
			switch name {
			case "roles":
				x["name"] = roleName(k)
			case "states":
				x["name"] = place(k)
			case "reports":
				reason, _ := jobReasonOf(k)
				x["name"] = reason.Text
			}
		}
		out[name] = list
	}
	writeJSON(w, http.StatusOK, out)
}
