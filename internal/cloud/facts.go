package cloud

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// What guests ask before they book (T194). The hotel answers a fixed list of
// questions; every answer says when it was given. What nobody has answered is
// shown as unknown, never as "no", and nothing here is worked out or guessed.

type factAsk struct {
	Code     string `json:"code"`
	Question string `json:"question"`
	Name     string `json:"name"`  // for a comparison and search engines
	Extra    bool   `json:"extra"` // "yes, for extra money" is an answer
	About    string `json:"-"`     // the topic guests' reviews mention it under
	facility string // the guide.Facilities key a yes also stands for
	same     bool   // and a no against: no pool is no pool, but no Wi-Fi in rooms may leave some at reception
}

// factAsks are in the order guests see them.
var factAsks = []factAsk{
	{"power", "Is there light all day and all night?", "Light day and night", false, "power", "power", false},
	{"hot_water", "Is there hot water in the rooms?", "Hot water in rooms", false, "water", "", false},
	{"wifi", "Is there Wi-Fi in the rooms?", "Wi-Fi in rooms", true, "wifi", "wifi", false},
	{"breakfast", "Is breakfast included?", "Breakfast included", true, "food", "", false},
	{"meals", "Can I get dinner at the hotel?", "Dinner at the hotel", false, "food", "", false},
	{"parking", "Is there parking?", "Parking", true, "safe", "parking", true},
	{"pool", "Is there a swimming pool guests can use?", "Swimming pool", true, "", "pool", true},
	{"late", "Can I check in late at night?", "Late check-in", false, "", "", false},
	{"airport", "Can you pick me up from the airport or park?", "Pick-up", true, "", "", false},
	{"extra_bed", "Can I get an extra bed or a baby cot?", "Extra bed or cot", true, "", "", false},
	{"step_free", "Can I get from the street to a room without steps?", "No steps to a room", false, "", "", false},
	{"lift", "Is there a lift?", "Lift", false, "", "", false},
	{"wheel_room", "Is there a room a wheelchair can move around in?", "Room for a wheelchair", false, "", "", false},
	{"wheel_bath", "Is there a bathroom a wheelchair user can use?", "Bathroom for a wheelchair user", false, "", "", false},
}

const (
	factNote      = 140
	questionsMost = 10
	factOld       = 180 * 24 * time.Hour // the owner is asked to look again; guests always see the month
)

type fact struct {
	factAsk
	Answer  string `json:"answer"` // yes, paid, no or "" when nobody has said
	Note    string `json:"note"`
	Checked string `json:"checked_at"`
	Rev     int64  `json:"rev"`
	Old     bool   `json:"old"`
	Clash   bool   `json:"clash"` // the amenities list says something else
	Many    int    `json:"-"`     // reviews that mention it
}

// Known says whether the answer can be passed on to guests.
func (f fact) Known() bool { return f.Answer != "" && !f.Clash }

func (f fact) Words() string {
	switch f.Answer {
	case "yes":
		return "Yes"
	case "paid":
		if f.Code == "breakfast" {
			return "No, it costs extra"
		}
		return "Yes, for extra money"
	case "no":
		return "No"
	}
	return ""
}

func (f fact) Month() string {
	if len(f.Checked) < 7 {
		return ""
	}
	return stayedIn(f.Checked[:7])
}

type hotelAnswer struct {
	ID       int64  `json:"id"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// facts are a hotel's answers to every question, unanswered ones too.
func (s *Server) facts(ctx context.Context, tenant int64) ([]fact, error) {
	all, err := s.factsOf(ctx, []int64{tenant})
	return all[tenant], err
}

func (s *Server) factsOf(ctx context.Context, tenants []int64) (map[int64][]fact, error) {
	out := map[int64][]fact{}
	for _, id := range tenants {
		list, has := make([]fact, len(factAsks)), 0
		var amenities string
		err := s.control.db.QueryRowContext(ctx, `SELECT amenities FROM public_pages WHERE tenant_id=?`, id).Scan(&amenities)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		has = guide.Bits(strings.Split(amenities, "\n"))
		for i, a := range factAsks {
			list[i].factAsk = a
		}
		rows, err := s.control.db.QueryContext(ctx, `SELECT code,answer,note,checked_at,rev FROM hotel_facts WHERE tenant_id=?`, id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var f fact
			if err := rows.Scan(&f.Code, &f.Answer, &f.Note, &f.Checked, &f.Rev); err != nil {
				rows.Close()
				return nil, err
			}
			i := slices.IndexFunc(factAsks, func(a factAsk) bool { return a.Code == f.Code })
			if i < 0 {
				continue // a question no longer asked
			}
			f.factAsk = factAsks[i]
			f.Old = f.Checked < stamp(s.now().Add(-factOld))
			f.Clash = f.Answer == "no" && f.same && has&factBit(f.facility) != 0
			list[i] = f
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		out[id] = list
	}
	return out, nil
}

func factBit(facility string) int {
	for i, f := range guide.Facilities {
		if facility != "" && f.Key == facility {
			return 1 << i
		}
	}
	return 0
}

// factBits puts a hotel's answers over what its amenities list says, for the
// search filters: a yes adds, and a no beside a list that says otherwise is
// left out until the hotel puts it right. pairs is "code answer" by commas.
func factBits(has int, pairs string) int {
	for _, p := range strings.Split(pairs, ",") {
		code, answer, _ := strings.Cut(p, " ")
		for _, a := range factAsks {
			if a.Code != code {
				continue
			}
			if answer == "no" {
				if a.same {
					has &^= factBit(a.facility)
				}
			} else {
				has |= factBit(a.facility)
			}
		}
	}
	return has
}

func (s *Server) hotelAnswers(ctx context.Context, tenant int64) ([]hotelAnswer, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT id,question,answer FROM hotel_questions WHERE tenant_id=? ORDER BY id LIMIT ?`, tenant, questionsMost)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []hotelAnswer{}
	for rows.Next() {
		var a hotelAnswer
		if err := rows.Scan(&a.ID, &a.Question, &a.Answer); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---- for guests ----

// hotelQuestions shows every question: the hotel's answers, what guests'
// reviews mention, and which nobody has answered yet.
func (s *Server) hotelQuestions(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	ctx := r.Context()
	list, err := s.facts(ctx, t.ID)
	var own []hotelAnswer
	if err == nil {
		own, err = s.hotelAnswers(ctx, t.ID)
	}
	var recent []stayReview
	if err == nil {
		recent, err = s.someReviews(ctx, t.ID, 0, topicReviews, 0)
	}
	if err != nil {
		s.log.Error("hotel questions", "hotel", t.Slug, "err", err)
		s.page(w, http.StatusServiceUnavailable, "message", map[string]any{"Title": "We can't show the answers now", "Text": "Please try again in a minute."})
		return
	}
	many := map[string]int{}
	for _, x := range countTopics(recent) {
		many[x.Key] = x.Many
	}
	var known, open []fact
	for _, f := range list {
		f.Many = many[f.About]
		if f.Known() {
			known = append(known, f)
		} else {
			open = append(open, f)
		}
	}
	c := s.contactFor(ctx, t)
	meta := pageMeta{Title: "Questions about " + t.Name, Description: "What " + t.Name + " says about light, water, Wi-Fi, breakfast, parking and getting around.", Canonical: s.HotelURL(t.Slug) + "questions",
		NoIndex: len(known)+len(own) < 3} // nothing worth finding yet
	s.page(w, http.StatusOK, "questions", map[string]any{"Meta": meta, "Tenant": t, "Base": prefix + "/", "Known": known, "Open": open, "Own": own, "Contact": c,
		"WhatsApp": s.whatsappLink(ctx, t, "Hello "+t.Name+", I have a question before I book: ")})
}

// ---- for the hotel ----

func (s *Server) factRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /owner/api/facts", s.ownerAuth(s.ownerFacts))
	m.HandleFunc("POST /owner/api/facts", s.ownerAuth(s.ownerFacts))
	m.HandleFunc("POST /owner/api/questions", s.ownerAuth(s.ownerQuestion))
}

func (s *Server) ownerFacts(w http.ResponseWriter, r *http.Request, t Tenant) {
	if r.Method == http.MethodPost {
		var in struct {
			Code, Answer, Note string
			Rev                int64 // what the screen showed; 0 when it had no answer
			Still              bool  // every answer was read again and is still right
		}
		err := readJSON(w, r, &in, 4<<10)
		if err == nil {
			if in.Still {
				_, err = s.control.db.ExecContext(r.Context(), `UPDATE hotel_facts SET checked_at=?,rev=rev+1 WHERE tenant_id=?`, stamp(s.now()), t.ID)
			} else {
				err = s.saveFact(r.Context(), t.ID, in.Code, in.Answer, in.Note, in.Rev)
			}
		}
		if err != nil {
			s.writeErr(w, err)
			return
		}
		s.factsChanged(r.Context(), t.ID)
	}
	list, err := s.facts(r.Context(), t.ID)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	own, err := s.hotelAnswers(r.Context(), t.ID)
	s.reply(w, map[string]any{"facts": list, "questions": own, "most": questionsMost}, err)
}

// factsChanged has search read this hotel's listing again.
func (s *Server) factsChanged(ctx context.Context, tenant int64) {
	if _, err := s.control.db.ExecContext(ctx, `UPDATE listings SET dirty=dirty+1 WHERE tenant_id=?`, tenant); err != nil {
		s.log.Error("facts to search", "err", err)
	}
}

func (s *Server) saveFact(ctx context.Context, tenant int64, code, answer, note string, rev int64) error {
	i := slices.IndexFunc(factAsks, func(a factAsk) bool { return a.Code == code })
	if i < 0 {
		return bad("that question isn't asked any more. Open the page again")
	}
	if answer != "" && answer != "yes" && answer != "no" && !(answer == "paid" && factAsks[i].Extra) {
		return bad("choose one of the answers")
	}
	note, err := tidyLine(note, factNote, "note")
	if err != nil {
		return err
	}
	var res sql.Result
	switch {
	case answer == "": // back to "not said"
		res, err = s.control.db.ExecContext(ctx, `DELETE FROM hotel_facts WHERE tenant_id=? AND code=? AND rev=?`, tenant, code, rev)
	case rev == 0:
		res, err = s.control.db.ExecContext(ctx, `INSERT INTO hotel_facts(tenant_id,code,answer,note,checked_at) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, tenant, code, answer, note, stamp(s.now()))
	default:
		res, err = s.control.db.ExecContext(ctx, `UPDATE hotel_facts SET answer=?,note=?,checked_at=?,rev=rev+1 WHERE tenant_id=? AND code=? AND rev=?`, answer, note, stamp(s.now()), tenant, code, rev)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 && (answer != "" || rev != 0) {
		return errFactChanged
	}
	return nil
}

var errFactChanged = conflict("someone changed this answer while you had it open. Look at it again")

func (s *Server) ownerQuestion(w http.ResponseWriter, r *http.Request, t Tenant) {
	var in struct {
		ID               int64
		Question, Answer string
		Delete           bool
	}
	if err := readJSON(w, r, &in, 8<<10); err != nil {
		s.writeErr(w, err)
		return
	}
	if err := s.saveQuestion(r.Context(), t.ID, in.ID, in.Question, in.Answer, in.Delete); err != nil {
		s.writeErr(w, err)
		return
	}
	list, err := s.hotelAnswers(r.Context(), t.ID)
	s.reply(w, list, err)
}

func (s *Server) saveQuestion(ctx context.Context, tenant, id int64, question, answer string, remove bool) error {
	var res sql.Result
	var err error
	if remove {
		res, err = s.control.db.ExecContext(ctx, `DELETE FROM hotel_questions WHERE tenant_id=? AND id=?`, tenant, id)
	} else {
		if question, err = tidyLine(question, 120, "question"); err != nil {
			return err
		}
		if answer, err = tidyLine(answer, 500, "answer"); err != nil {
			return err
		}
		if question == "" || answer == "" {
			return bad("write the question and the answer")
		}
		if id == 0 {
			res, err = s.control.db.ExecContext(ctx, `INSERT INTO hotel_questions(tenant_id,question,answer,updated_at) SELECT ?1,?2,?3,?4 WHERE (SELECT count(*) FROM hotel_questions WHERE tenant_id=?1)<?5`, tenant, question, answer, stamp(s.now()), questionsMost)
		} else {
			res, err = s.control.db.ExecContext(ctx, `UPDATE hotel_questions SET question=?,answer=?,updated_at=? WHERE tenant_id=? AND id=?`, question, answer, stamp(s.now()), tenant, id)
		}
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		if id == 0 && !remove {
			return bad("you can add up to %d questions. Change or delete one first", questionsMost)
		}
		return bad("that question is gone. Open the page again")
	}
	return nil
}

// tidyLine tidies words for one line of a public page.
func tidyLine(s string, most int, what string) (string, error) {
	s, err := cleanHelp(s)
	if err != nil {
		return "", err
	}
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > most {
		return "", bad("keep the %s under %s letters", what, strconv.Itoa(most))
	}
	return s, nil
}
