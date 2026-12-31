package guide

// The audit of exact positions (T220): of the positions we call exact, are
// at least 99 in 100 on the right building?
//
// It is worth something only when nobody can steer it, so the rules are kept
// by the program and the database, not by good intentions:
//
//   - The sample is a simple random one of every public position called
//     exact, drawn by a seed the server picks, and written down whole, with
//     the reason for the audit, before anybody looks. It can't be drawn again
//     quietly: one that is given up stays in the list, with why.
//   - Two people look at each position without seeing each other's answer,
//     who approved it, or that there was an answer before. Nobody looks at a
//     position they approved, proposed or checked before. When the two
//     differ, a third looks, and isn't told so.
//   - Nobody sees how the audit is going until it is finished, so nobody can
//     stop it while it looks good.
//   - "Can't tell", people who don't agree and a position nobody looked at
//     all count as not right. A position moved after the draw is still judged
//     where it was.
//   - 99% is said only when the exact one-sided 95% lower bound is 0.99 or
//     more. A result is about the positions of its day: it ends after six
//     months, when many positions are new since, or when the rules change.
//
// How many hotels have an exact position at all is another number (coverage),
// and is never mixed with this one.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// auditRules changes when what counts as right changes: results under the
	// old rules then no longer hold.
	auditRules  = 1
	auditTarget = .99
	auditSure   = .95
	auditHold   = 45 * time.Minute     // how long a position is kept for one person
	auditFor    = 182 * 24 * time.Hour // how long a result holds
	auditNew    = .05                  // the share of positions that may be new since
	auditSpot   = 75.0                 // metres: found further away than this isn't "right"
	auditMost   = 2000
)

// AuditVerdicts are the answers a person can give.
var AuditVerdicts = map[string]string{
	"right":    "The hotel’s building or gate is at the pin",
	"near":     "The hotel is close by, but not at the pin",
	"street":   "Only the street is right",
	"place":    "Another part of town, another town or another state",
	"other":    "Another hotel or branch is at the pin",
	"gone":     "The hotel has closed, moved or changed its name",
	"cannot":   "I can’t tell",
	"no_proof": "I found no proof I may use",
}

// AuditProofs are what an answer may rest on. Looking at someone else's map
// is not among them: our own pins may have come from there.
var AuditProofs = map[string]string{
	"visit": "I went there",
	"know":  "I know the place in person",
	"call":  "The hotel described it on the phone",
	"photo": "A dated photo of the gate or sign, sent or shown by the hotel",
	"page":  "The hotel’s own website or page",
	"none":  "Nothing I could use",
}

// answerOf sorts a verdict into what the audit counts.
func answerOf(verdict string) string {
	switch verdict {
	case "right":
		return "right"
	case "cannot", "no_proof":
		return "unclear"
	}
	return "wrong"
}

// auditPool is every public position called exact, in a fixed order.
type auditPin struct {
	hotel, pin, lat, lng             int64
	name, address, city, state       string
	source, approvedBy, approvedWhen string
}

func auditPool(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) ([]auditPin, error) {
	rows, err := q.Query(outcomesSQL("public") + `SELECT r.id,p.id,p.lat_e6,p.lng_e6,h.name,h.address,h.city,r.state,p.source,p.decided_by,p.decided_at
	 FROM result r JOIN hotels h ON h.id=r.id JOIN pins p ON p.hotel_id=r.id AND p.status='approved' WHERE r.outcome='building' ORDER BY r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []auditPin
	for rows.Next() {
		var a auditPin
		if err := rows.Scan(&a.hotel, &a.pin, &a.lat, &a.lng, &a.name, &a.address, &a.city, &a.state, &a.source, &a.approvedBy, &a.approvedWhen); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// drawOrder is the order a seed puts a hotel in.
func drawOrder(seed, hotel int64) uint64 {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(seed))
	binary.BigEndian.PutUint64(b[8:], uint64(hotel))
	s := sha256.Sum256(b[:])
	return binary.BigEndian.Uint64(s[:8])
}

// NewAudit is what is fixed before an audit is drawn.
type NewAudit struct {
	Size    int
	Purpose string
	LeftOut []int64 // the pilot's hotels: what mistakes were learned from can't show they are gone
	Again   bool    // hotels of earlier audits may be drawn again
}

// StartAudit draws an audit and writes it down whole.
func (g *Store) StartAudit(ctx context.Context, who string, n NewAudit) (id int64, err error) {
	n.Purpose = clean(n.Purpose, 500)
	switch {
	case n.Size < 1 || n.Size > auditMost:
		return 0, problem("choose between 1 and %d positions", auditMost)
	case len(n.Purpose) < 20:
		return 0, problem("write why you audit now, and how the people who look were chosen")
	case len(n.LeftOut) > 5000:
		return 0, problem("leave out at most 5,000 hotels")
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	seed := int64(binary.BigEndian.Uint64(b[:]) >> 12) // short enough for a spreadsheet to keep whole
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var open int64
		if err := tx.QueryRow(`SELECT count(*) FROM map_audits WHERE status='open'`).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return problem("an audit is open. Finish it, or give it up with a reason, before a new one")
		}
		out := map[int64]bool{}
		for _, id := range n.LeftOut {
			out[id] = true
		}
		if !n.Again {
			rows, err := tx.Query(`SELECT DISTINCT hotel_id FROM map_audit_items`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					return err
				}
				out[id] = true
			}
			if err := rows.Err(); err != nil {
				return err
			}
			rows.Close()
		}
		all, err := auditPool(tx)
		if err != nil {
			return err
		}
		f := sha256.New()
		pool, left := all[:0:0], 0
		for _, p := range all {
			if out[p.hotel] {
				left++
				continue
			}
			fmt.Fprintf(f, "%d|%d|%d|%d\n", p.hotel, p.pin, p.lat, p.lng)
			pool = append(pool, p)
		}
		if len(pool) < n.Size {
			return problem("only %d exact positions can be drawn. Choose fewer, or check more hotels first", len(pool))
		}
		sort.Slice(pool, func(i, j int) bool {
			a, b := drawOrder(seed, pool[i].hotel), drawOrder(seed, pool[j].hotel)
			return a < b || a == b && pool[i].hotel < pool[j].hotel
		})
		res, err := tx.Exec(`INSERT INTO map_audits(seed,rules,population,left_out,size,cohort,purpose,created_by,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			seed, auditRules, len(pool), left, n.Size, fmt.Sprintf("%x", f.Sum(nil))[:16], n.Purpose, who, g.ts())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		add, err := tx.Prepare(`INSERT INTO map_audit_items(audit_id,n,hotel_id,pin_id,lat_e6,lng_e6,name,address,city,state,source,approved_by,approved_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer add.Close()
		for i, p := range pool[:n.Size] {
			if _, err := add.Exec(id, i+1, p.hotel, p.pin, p.lat, p.lng, p.name, p.address, p.city, p.state, p.source, p.approvedBy, p.approvedWhen); err != nil {
				return err
			}
		}
		return g.log(tx, who, "map_audit_drawn", 0, fmt.Sprintf("audit %d: %d of %d exact positions, seed %d", id, n.Size, len(pool), seed))
	})
	return id, err
}

// notTheirs: a person never judges a position they approved, sent to be
// approved, or checked before.
const notTheirs = `i.approved_by!=?1 AND NOT EXISTS (SELECT 1 FROM pin_checks c WHERE c.pin_id=i.pin_id AND c.who=?1)
	 AND NOT EXISTS (SELECT 1 FROM audit a WHERE a.hotel_id=i.hotel_id AND a.who=?1 AND a.action LIKE 'pin%')
	 AND NOT EXISTS (SELECT 1 FROM map_audit_looks l WHERE l.item_id=i.id AND l.who=?1)`

// AuditNext gives a person the next position to look at and keeps it for
// them. It says nothing about who looked before, or whether anyone did.
func (g *Store) AuditNext(ctx context.Context, who string) (Row, error) {
	now := g.ts()
	var id int64
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		// Room for this person: two look, and a third when those two differ.
		// Positions others are looking at now count as looked at.
		err := tx.QueryRow(`SELECT i.id FROM map_audit_items i JOIN map_audits a ON a.id=i.audit_id AND a.status='open'
		 LEFT JOIN map_audit_desk m ON m.item_id=i.id AND m.who=?1
		 WHERE i.answer='' AND coalesce(m.passed,'')='' AND `+notTheirs+`
		  AND (SELECT count(*) FROM map_audit_looks l WHERE l.item_id=i.id)+(SELECT count(*) FROM map_audit_desk d WHERE d.item_id=i.id AND d.who!=?1 AND d.passed='' AND d.until>=?2)
		   < CASE WHEN (SELECT count(*) FROM map_audit_looks l WHERE l.item_id=i.id)<2 THEN 2 ELSE 3 END
		 ORDER BY coalesce(m.until,'')>=?2 DESC, i.n LIMIT 1`, who, now).Scan(&id)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO map_audit_desk(item_id,who,until) VALUES(?,?,?) ON CONFLICT(item_id,who) DO UPDATE SET until=excluded.until`, id, who, g.Now().Add(auditHold).UTC().Format(time.RFC3339))
		return err
	})
	if err != nil || id == 0 {
		return nil, err
	}
	rows, err := g.rows(ctx, `SELECT i.id,i.name,i.address,i.city,i.state,i.lat_e6,i.lng_e6,coalesce((SELECT phone FROM hotels h WHERE h.id=i.hotel_id),'') phone FROM map_audit_items i WHERE i.id=?`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// AuditLook is one person's answer about one position.
type AuditLook struct {
	Verdict, Proof, Note string
	Lat, Lng             *float64 // where they found the hotel
}

// AnswerAudit writes an answer down. It can't be changed afterwards.
func (g *Store) AnswerAudit(ctx context.Context, who string, item int64, l AuditLook) error {
	l.Note = clean(l.Note, 400)
	kind := answerOf(l.Verdict)
	switch {
	case AuditVerdicts[l.Verdict] == "":
		return problem("choose one of the answers")
	case AuditProofs[l.Proof] == "":
		return problem("say what your answer rests on")
	case kind != "unclear" && l.Proof == "none":
		return problem("without proof the answer is “I can’t tell” or “no proof”")
	case kind != "unclear" && len(l.Note) < 10:
		return problem("write what you saw or heard, for example: the manager said the gate faces the filling station")
	case (l.Lat == nil) != (l.Lng == nil):
		return problem("give the whole position, or none")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var state, status, answer string
		var lat, lng int64
		var theirs, kept bool
		err := tx.QueryRow(`SELECT i.state,a.status,i.answer,i.lat_e6,i.lng_e6,NOT (`+notTheirs+`),
		 EXISTS(SELECT 1 FROM map_audit_desk d WHERE d.item_id=i.id AND d.who=?1 AND d.passed='' AND d.until>=?3)
		 FROM map_audit_items i JOIN map_audits a ON a.id=i.audit_id WHERE i.id=?2`, who, item, g.ts()).Scan(&state, &status, &answer, &lat, &lng, &theirs, &kept)
		switch {
		case err != nil:
			return missing(err)
		case status != "open" || answer != "":
			return problem("this position is finished. Take the next one")
		case theirs:
			return problem("you approved, sent or checked this position before, so someone else must look at it")
		case !kept:
			return problem("this position went back in line, because it was open for a long time. Take the next one")
		}
		var fLat, fLng any
		if l.Lat != nil {
			if w := CheckPin(state, *l.Lat, *l.Lng); w != "" {
				return problem("the position you found can't be used: %s", w)
			}
			if m := Km(float64(lat)/1e6, float64(lng)/1e6, *l.Lat, *l.Lng) * 1000; kind == "right" && m > auditSpot {
				return problem("you found the hotel %.0f metres from the pin, so the pin isn't right", m)
			}
			fLat, fLng = int64(math.Round(*l.Lat*1e6)), int64(math.Round(*l.Lng*1e6))
		}
		if _, err := tx.Exec(`INSERT INTO map_audit_looks(item_id,who,verdict,proof,note,lat_e6,lng_e6,created_at) VALUES(?,?,?,?,?,?,?,?)`, item, who, l.Verdict, l.Proof, l.Note, fLat, fLng, g.ts()); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM map_audit_desk WHERE item_id=? AND who=?`, item, who); err != nil {
			return err
		}
		looks, err := verdictsOf(tx, item)
		if err != nil {
			return err
		}
		if a := settle(looks); a != "" {
			if _, err := tx.Exec(`UPDATE map_audit_items SET answer=? WHERE id=?`, a, item); err != nil {
				return err
			}
		}
		// What was answered isn't in the log: people who look can read it.
		return g.log(tx, who, "map_audit_look", 0, "looked at one position of the audit")
	})
}

func verdictsOf(tx *sql.Tx, item int64) ([]string, error) {
	rows, err := tx.Query(`SELECT verdict FROM map_audit_looks WHERE item_id=?`, item)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, answerOf(v))
	}
	return out, rows.Err()
}

// settle is the answer two or three people give together, or "" while one
// more has to look.
func settle(looks []string) string {
	n := map[string]int{}
	for _, l := range looks {
		n[l]++
	}
	switch {
	case len(looks) < 2:
		return ""
	case n["right"] >= 2:
		return "right"
	case n["wrong"] >= 2:
		return "wrong"
	case len(looks) == 2 && n["unclear"] < 2:
		return "" // they differ
	}
	return "unclear"
}

// PassAudit: this person won't look at this one, because they know the hotel
// too well or can't reach it. It goes to someone else.
func (g *Store) PassAudit(ctx context.Context, who string, item int64, why string) error {
	if why != "know" && why != "reach" {
		return problem("say why you leave it to someone else")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := one(tx.Exec(`UPDATE map_audit_desk SET passed=? WHERE item_id=? AND who=? AND passed=''`, why, item, who)); err != nil {
			return err
		}
		return g.log(tx, who, "map_audit_passed", 0, "left one position of the audit to someone else: "+map[string]string{"know": "too close to the hotel", "reach": "could not reach it"}[why])
	})
}

// AuditResult is what an audit came to. It is worked out once, when the
// audit is finished, and kept.
type AuditResult struct {
	Size       int     `json:"size"`
	Population int     `json:"population"`
	Right      int     `json:"right"`
	Wrong      int     `json:"wrong"`
	Unclear    int     `json:"unclear"` // can't tell, or three people with three answers
	Unlooked   int     `json:"unlooked"`
	Lower      float64 `json:"lower"` // one-sided 95% bounds of right out of size
	Upper      float64 `json:"upper"`
	Shows99    bool    `json:"shows_99"`
	Needed     int     `json:"needed"`    // positions that would show 99% with as many not right
	WrongPlace int     `json:"far_wrong"` // another part of town, town or state
	Two        int     `json:"two"`       // positions two people looked at first
	Agreed     int     `json:"agreed"`    // of those, the two said the same
	Reviewers  int     `json:"reviewers"`
	// How wrong, by the first of the answers that said so.
	Kinds  map[string]int `json:"kinds"`
	Proofs map[string]int `json:"proofs"`
	States []AuditState   `json:"states"`
	Why    string         `json:"why,omitempty"` // why it doesn't show 99%
}

// AuditState is one state's part. Too few for a claim of its own.
type AuditState struct {
	State string `json:"state"`
	Size  int    `json:"size"`
	Right int    `json:"right"`
}

func auditResult(tx *sql.Tx, id int64, population int) (AuditResult, error) {
	r := AuditResult{Population: population, Kinds: map[string]int{}, Proofs: map[string]int{}}
	rows, err := tx.Query(`SELECT i.id,i.state,i.answer,coalesce(l.who,''),coalesce(l.verdict,''),coalesce(l.proof,'') FROM map_audit_items i
	 LEFT JOIN map_audit_looks l ON l.item_id=i.id WHERE i.audit_id=? ORDER BY i.n,l.created_at,l.rowid`, id)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	type line struct {
		state, answer string
		looks, kinds  []string
	}
	var order []int64
	by, who := map[int64]*line{}, map[string]bool{}
	for rows.Next() {
		var item int64
		var state, answer, person, verdict, proof string
		if err := rows.Scan(&item, &state, &answer, &person, &verdict, &proof); err != nil {
			return r, err
		}
		l := by[item]
		if l == nil {
			l = &line{state: state, answer: answer}
			by[item], order = l, append(order, item)
		}
		if person != "" {
			who[person] = true
			r.Proofs[proof]++
			l.looks, l.kinds = append(l.looks, answerOf(verdict)), append(l.kinds, verdict)
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	states := map[string]*AuditState{}
	for _, item := range order {
		l := by[item]
		r.Size++
		s := states[l.state]
		if s == nil {
			s = &AuditState{State: l.state}
			states[l.state] = s
		}
		s.Size++
		if len(l.looks) >= 2 {
			r.Two++
			if l.looks[0] == l.looks[1] {
				r.Agreed++
			}
		}
		switch l.answer {
		case "right":
			r.Right++
			s.Right++
		case "wrong":
			r.Wrong++
			for i, k := range l.kinds {
				if l.looks[i] == "wrong" {
					r.Kinds[k]++
					if k == "place" {
						r.WrongPlace++
					}
					break
				}
			}
		case "unclear":
			r.Unclear++
		default:
			r.Unlooked++
		}
	}
	for _, s := range states {
		r.States = append(r.States, *s)
	}
	sort.Slice(r.States, func(i, j int) bool { return r.States[i].State < r.States[j].State })
	r.Reviewers = len(who)
	r.Lower, r.Upper = LowerBound(r.Right, r.Size, auditSure), UpperBound(r.Right, r.Size, auditSure)
	r.Needed = MinAuditForTarget(auditTarget, auditSure, r.Size-r.Right)
	least := MinAuditForTarget(auditTarget, auditSure, 0)
	switch {
	case r.Size < least:
		r.Why = fmt.Sprintf("%d positions are too few: with every one right, 99%% needs %d", r.Size, least)
	case r.Lower < auditTarget:
		r.Why = fmt.Sprintf("%d of %d were not shown to be right. With that many, 99%% needs %d positions", r.Size-r.Right, r.Size, r.Needed)
	default:
		r.Shows99 = true
	}
	return r, nil
}

// FinishAudit ends an audit and works out its result. statement says who the
// people were who looked and why they can be trusted. Positions not looked at
// count as not right, so finishing early never helps.
func (g *Store) FinishAudit(ctx context.Context, who string, id int64, statement string, early bool) (AuditResult, error) {
	statement = clean(statement, 500)
	var r AuditResult
	if len(statement) < 20 {
		return r, problem("write who looked, and that they had nothing to do with placing these positions")
	}
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		var status string
		var population int
		if err := tx.QueryRow(`SELECT status,population FROM map_audits WHERE id=?`, id).Scan(&status, &population); err != nil {
			return missing(err)
		}
		if status != "open" {
			return problem("this audit is finished already")
		}
		var err error
		if r, err = auditResult(tx, id, population); err != nil {
			return err
		}
		if r.Unlooked > 0 && !early {
			return problem("%d positions are not decided yet. If you finish now, they count as not right", r.Unlooked)
		}
		b, _ := json.Marshal(r)
		if _, err := tx.Exec(`UPDATE map_audits SET status='finished',statement=?,result=?,ended_by=?,ended_at=? WHERE id=?`, statement, string(b), who, g.ts(), id); err != nil {
			return err
		}
		return g.log(tx, who, "map_audit_finished", 0, fmt.Sprintf("audit %d: %d of %d right, lower bound %.4f", id, r.Right, r.Size, r.Lower))
	})
	return r, err
}

// GiveUpAudit ends an audit without a result. It stays in the list.
func (g *Store) GiveUpAudit(ctx context.Context, who string, id int64, why string) error {
	if why = clean(why, 500); len(why) < 20 {
		return problem("write why the audit is given up. It stays in the list with the reason")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := one(tx.Exec(`UPDATE map_audits SET status='given_up',statement=?,ended_by=?,ended_at=? WHERE id=? AND status='open'`, why, who, g.ts(), id)); err != nil {
			return err
		}
		return g.log(tx, who, "map_audit_given_up", 0, fmt.Sprintf("audit %d: %s", id, why))
	})
}

// Certificate says whether 99% may be claimed now, and what for.
type Certificate struct {
	Holds   bool     `json:"holds"`
	Audit   int64    `json:"audit"` // the last finished one
	Date    string   `json:"date"`
	Until   string   `json:"until"`
	Reasons []string `json:"reasons"` // why it doesn't hold
	Lower   float64  `json:"lower"`
	// Exact positions out of all public hotels: another number.
	Exact  int64 `json:"exact"`
	Public int64 `json:"public"`
	New    int64 `json:"new"` // exact positions approved since the draw
}

// Certified works out, from the last finished audit, whether it still speaks
// for the positions guests see today.
func (g *Store) Certified(ctx context.Context) (Certificate, error) {
	// It also ends by itself after some months, so it is kept a minute at most.
	return keep(ctx, g, "certified|"+g.Now().UTC().Format("2006-01-02T15:04"), g.certified)
}

func (g *Store) certified(ctx context.Context) (Certificate, error) {
	c := Certificate{Reasons: []string{}}
	tx, err := g.DB.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	var drawn, ended, result string
	var rules, later int
	err = tx.QueryRow(`SELECT id,rules,created_at,ended_at,result FROM map_audits WHERE status='finished' ORDER BY ended_at DESC,id DESC LIMIT 1`).Scan(&c.Audit, &rules, &drawn, &ended, &result)
	if err != nil && err != sql.ErrNoRows {
		return c, err
	}
	// Positions called exact today, and those approved since the draw.
	if err := tx.QueryRow(outcomesSQL("public")+`SELECT count(*),coalesce(sum(r.outcome='building'),0),
	 coalesce(sum(r.outcome='building' AND EXISTS(SELECT 1 FROM pins p WHERE p.hotel_id=r.id AND p.status='approved' AND p.decided_at>?)),0) FROM result r`, drawn).Scan(&c.Public, &c.Exact, &c.New); err != nil {
		return c, err
	}
	if c.Audit == 0 {
		c.New = 0
		c.Reasons = append(c.Reasons, "No audit has been finished. Nobody knows yet how many positions are right")
		return c, nil
	}
	var r AuditResult
	if err := json.Unmarshal([]byte(result), &r); err != nil {
		return c, err
	}
	at, _ := time.Parse(time.RFC3339, ended)
	c.Date, c.Until, c.Lower = ended, at.Add(auditFor).Format(time.RFC3339), r.Lower
	if !r.Shows99 {
		c.Reasons = append(c.Reasons, "The last audit doesn't show it: "+r.Why)
	}
	if g.Now().After(at.Add(auditFor)) {
		c.Reasons = append(c.Reasons, "The last audit is more than six months old")
	}
	if rules != auditRules {
		c.Reasons = append(c.Reasons, "What counts as right has changed since the last audit")
	}
	if float64(c.New) > auditNew*float64(c.Exact) {
		c.Reasons = append(c.Reasons, fmt.Sprintf("%d of %d exact positions were approved after the audit was drawn. More than %.0f in 100 are new, so it no longer speaks for them", c.New, c.Exact, auditNew*100))
	}
	if err := tx.QueryRow(`SELECT count(*) FROM map_audits WHERE status='given_up' AND created_at>?`, ended).Scan(&later); err != nil {
		return c, err
	}
	if later > 0 {
		c.Reasons = append(c.Reasons, "A later audit was given up. Finish one before the claim is made again")
	}
	c.Holds = len(c.Reasons) == 0
	return c, nil
}

// Audits lists every audit, newest first, given up ones too. An open one
// shows only how much is done, never how it is going.
func (g *Store) Audits(ctx context.Context, who string) (Row, error) {
	list, err := g.rows(ctx, `SELECT a.id,a.seed,a.population,a.left_out,a.size,a.cohort,a.purpose,a.status,a.statement,a.result,a.created_by,a.created_at,a.ended_by,a.ended_at,
	 (SELECT count(*) FROM map_audit_items i WHERE i.audit_id=a.id AND i.answer!='') decided,
	 (SELECT count(*) FROM map_audit_looks l JOIN map_audit_items i ON i.id=l.item_id WHERE i.audit_id=a.id AND l.who=?) mine
	 FROM map_audits a ORDER BY a.id DESC LIMIT 50`, who)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		var r *AuditResult
		if s := a["result"].(string); s != "" {
			r = &AuditResult{}
			if err := json.Unmarshal([]byte(s), r); err != nil {
				return nil, err
			}
		}
		a["result"] = r
	}
	c, err := g.Certified(ctx)
	if err != nil {
		return nil, err
	}
	return Row{"rows": list, "claim": c, "sizes": auditSizes()}, nil
}

// auditSizes is how many positions allow how many mistakes. It never changes.
var auditSizes = sync.OnceValue(func() []Row {
	sizes := []Row{}
	for wrong := range 6 {
		sizes = append(sizes, Row{"wrong": int64(wrong), "size": int64(MinAuditForTarget(auditTarget, auditSure, wrong))})
	}
	return sizes
})

// AuditFaults lists the positions a finished audit found not right, for the
// people who put them right. An open audit gives nothing away.
func (g *Store) AuditFaults(ctx context.Context, id int64) ([]Row, error) {
	return g.rows(ctx, `SELECT i.hotel_id,i.name,i.address,i.city,i.state,i.answer,
	 coalesce((SELECT group_concat(l.verdict||': '||l.note,' / ') FROM map_audit_looks l WHERE l.item_id=i.id),'') why,
	 (SELECT l.lat_e6 FROM map_audit_looks l WHERE l.item_id=i.id AND l.lat_e6 IS NOT NULL ORDER BY l.created_at LIMIT 1) lat_e6,
	 (SELECT l.lng_e6 FROM map_audit_looks l WHERE l.item_id=i.id AND l.lat_e6 IS NOT NULL ORDER BY l.created_at LIMIT 1) lng_e6,
	 coalesce((SELECT h.lat_e6=i.lat_e6 AND h.lng_e6=i.lng_e6 FROM hotels h WHERE h.id=i.hotel_id),0) still
	 FROM map_audit_items i JOIN map_audits a ON a.id=i.audit_id AND a.status='finished' WHERE i.audit_id=? AND i.answer!='right' ORDER BY i.answer='wrong' DESC,i.n`, id)
}

// WriteAudit writes a finished audit as a file others can add up again. The
// people are A, B, C…; no name, phone or email is in it.
func (g *Store) WriteAudit(ctx context.Context, w io.Writer, id int64) error {
	var status string
	if err := g.DB.QueryRowContext(ctx, `SELECT status FROM map_audits WHERE id=?`, id).Scan(&status); err != nil {
		return missing(err)
	}
	if status == "open" {
		return problem("the audit is still open. Its file can be taken when it is finished")
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT i.n,i.hotel_id,i.name,i.city,i.state,i.lat_e6,i.lng_e6,i.source,i.approved_at,i.answer,coalesce(l.who,''),coalesce(l.verdict,''),coalesce(l.proof,''),coalesce(l.lat_e6,0),coalesce(l.lng_e6,0),coalesce(l.created_at,'')
	 FROM map_audit_items i LEFT JOIN map_audit_looks l ON l.item_id=i.id WHERE i.audit_id=? ORDER BY i.n,l.created_at,l.rowid`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	c := csv.NewWriter(w)
	c.Write([]string{"n", "hotel_id", "name", "city", "state", "lat", "lng", "source", "approved_on", "together", "person", "answer", "rests_on", "metres_away", "looked_on"})
	people := map[string]string{}
	deg := func(e6 int64) string { return strconv.FormatFloat(float64(e6)/1e6, 'f', 6, 64) }
	for rows.Next() {
		var n, hotel, lat, lng, fLat, fLng int64
		var name, city, state, source, approved, answer, who, verdict, proof, at string
		if err := rows.Scan(&n, &hotel, &name, &city, &state, &lat, &lng, &source, &approved, &answer, &who, &verdict, &proof, &fLat, &fLng, &at); err != nil {
			return err
		}
		if who != "" && people[who] == "" {
			people[who] = "Person " + strconv.Itoa(len(people)+1)
		}
		away := ""
		if fLat != 0 {
			away = strconv.FormatFloat(math.Round(Km(float64(lat)/1e6, float64(lng)/1e6, float64(fLat)/1e6, float64(fLng)/1e6)*1000), 'f', 0, 64)
		}
		c.Write([]string{strconv.FormatInt(n, 10), strconv.FormatInt(hotel, 10), sheetText(name), sheetText(city), state, deg(lat), deg(lng), source, letterDay(approved), answer, people[who], verdict, proof, away, letterDay(at)})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.Flush()
	return c.Error()
}

func letterDay(ts string) string { return strings.SplitN(ts, "T", 2)[0] }

// sheetText keeps a name from being read as a formula when the file is opened.
func sheetText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
