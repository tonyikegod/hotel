package guide

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

// auditTown makes n public hotels with a position ada approved at the
// building, and one of each kind the audit must leave out.
func auditTown(t *testing.T, n int) (*Store, *time.Time) {
	t.Helper()
	g := open(t)
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	tx, err := g.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	states := []string{"Lagos", "FCT", "Lagos"}
	mid := [][2]int{{6600000, 3350000}, {9060000, 7480000}, {6450000, 3480000}}
	add := func(id int, life, prec, status string) {
		k := id % 3
		lat, lng := mid[k][0]+(id/60)*300, mid[k][1]+(id%60)*300
		if _, err := tx.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,created_at,updated_at)
			VALUES(?,'t',?,?,?,?,'Town','5 Allen Avenue',1,'',0,?,?,?,?,'x','x')`, id, id, fmt.Sprint("Hotel ", id), fmt.Sprint("hotel ", id), states[k], life, lat, lng, prec); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO pins(id,hotel_id,lat_e6,lng_e6,source,class,status,precision,decided_by,decided_at,created_at) VALUES(?,?,?,?,'Pin desk','owner',?,?,'ada','2026-12-01T10:00:00Z','x')`, id, id, lat, lng, status, prec); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= n; i++ {
		add(i, "published", "building", "approved")
	}
	add(n+1, "published", "street", "approved")    // only the street
	add(n+2, "draft", "building", "approved")      // not public
	add(n+3, "published", "building", "candidate") // stored, but nobody approved it
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return g, &now
}

const why = "Before the owner says anything about 99%; two teachers in each state"

func say(t *testing.T, g *Store, who, verdict string) (item int64) {
	t.Helper()
	r, err := g.AuditNext(ctx, who)
	if err != nil {
		t.Fatal(err)
	}
	if r == nil {
		return 0
	}
	l := AuditLook{Verdict: verdict, Proof: "visit", Note: "Stood at the gate, the sign is above it"}
	if answerOf(verdict) == "unclear" {
		l.Proof = "none"
	}
	if err := g.AnswerAudit(ctx, who, r["id"].(int64), l); err != nil {
		t.Fatal(who, err)
	}
	return r["id"].(int64)
}

func no(t *testing.T, err error, words string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		t.Errorf("want a refusal with %q, got %v", words, err)
	}
}

// The draw: only positions called exact, the pilot's left out, the reason
// written first, one audit at a time, nothing changed or removed afterwards.
func TestAuditDraw(t *testing.T) {
	g, now := auditTown(t, 40)
	_, err := g.StartAudit(ctx, "owner", NewAudit{Size: 30})
	no(t, err, "write why")
	_, err = g.StartAudit(ctx, "owner", NewAudit{Size: 41, Purpose: why})
	no(t, err, "only 40")
	id, err := g.StartAudit(ctx, "owner", NewAudit{Size: 30, Purpose: why, LeftOut: []int64{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, g, `SELECT count(*) FROM map_audit_items WHERE hotel_id>40 OR hotel_id<4`); n != 0 {
		t.Errorf("%d hotels that don't belong were drawn", n)
	}
	if n := count(t, g, `SELECT population*1000+left_out FROM map_audits`); n != 37003 {
		t.Error("population and left out:", n)
	}
	_, err = g.StartAudit(ctx, "owner", NewAudit{Size: 3, Purpose: why})
	no(t, err, "an audit is open")
	for _, q := range []string{`UPDATE map_audits SET seed=1`, `UPDATE map_audits SET size=5`, `UPDATE map_audits SET purpose='better'`, `DELETE FROM map_audits`, `UPDATE map_audit_items SET lat_e6=1`,
		`UPDATE map_audit_items SET hotel_id=hotel_id+1 WHERE n=1`, `DELETE FROM map_audit_items WHERE n=1`,
		`INSERT INTO map_audit_items SELECT NULL,audit_id,31,40,40,1,1,'','','','','','','' FROM map_audit_items WHERE n=1`} {
		if _, err := g.DB.Exec(q); err == nil {
			t.Error("the database allowed", q)
		}
	}
	// Given up, it stays and says why; its hotels aren't drawn again.
	no(t, g.GiveUpAudit(ctx, "owner", id, "bad"), "why")
	if err := g.GiveUpAudit(ctx, "owner", id, "The second reviewer fell ill in the first week"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.DB.Exec(`UPDATE map_audits SET statement='x'`); err == nil {
		t.Error("the reason was changed")
	}
	_, err = g.StartAudit(ctx, "owner", NewAudit{Size: 11, Purpose: why})
	no(t, err, "only 10")
	*now = now.Add(time.Hour)
	if _, err = g.StartAudit(ctx, "owner", NewAudit{Size: 40, Purpose: why, Again: true}); err != nil {
		t.Fatal(err)
	}
	l, err := g.Audits(ctx, "x")
	if err != nil || len(l["rows"].([]Row)) != 2 {
		t.Fatal(l, err)
	}
	if n := count(t, g, `SELECT count(*) FROM (SELECT n,hotel_id FROM map_audit_items WHERE audit_id=2 AND n<=10 INTERSECT SELECT n,hotel_id FROM map_audit_items WHERE audit_id=1)`); n > 5 {
		t.Error("the second draw is the first again")
	}
}

// Who may look, and what an answer needs.
func TestAuditLooksAreIndependent(t *testing.T) {
	g, now := auditTown(t, 3)
	if _, err := g.StartAudit(ctx, "owner", NewAudit{Size: 3, Purpose: why}); err != nil {
		t.Fatal(err)
	}
	// ada approved them all; kemi checked hotel 1; ngozi proposed hotel 2.
	if r, _ := g.AuditNext(ctx, "ada"); r != nil {
		t.Fatal("the person who approved it was asked")
	}
	g.DB.Exec(`INSERT INTO pin_checks(pin_id,hotel_id,who,verdict,created_at) VALUES(1,1,'kemi','agree','x')`)
	g.DB.Exec(`INSERT INTO audit(who,action,hotel_id,created_at) VALUES('ngozi','pin_added',2,'x')`)
	item := func(hotel int) int64 {
		return int64(count(t, g, `SELECT id FROM map_audit_items WHERE hotel_id=?`, hotel))
	}
	good := AuditLook{Verdict: "right", Proof: "visit", Note: "Stood at the gate, the sign is above it"}
	no(t, g.AnswerAudit(ctx, "ada", item(1), good), "someone else")
	no(t, g.AnswerAudit(ctx, "kemi", item(1), good), "someone else")
	no(t, g.AnswerAudit(ctx, "ngozi", item(2), good), "someone else")
	no(t, g.AnswerAudit(ctx, "bola", item(1), good), "back in line") // never given to them
	seen := map[any]bool{}
	for range 5 {
		r, _ := g.AuditNext(ctx, "kemi")
		seen[r["name"]] = true
		for _, k := range []string{"source", "approved_by", "answer", "looks", "note", "why", "hotel_id"} {
			if _, ok := r[k]; ok {
				t.Error("the person looking is told", k)
			}
		}
	}
	if len(seen) != 1 || seen["Hotel 1"] {
		t.Error("kemi should keep one hotel, not hotel 1:", seen)
	}

	r, _ := g.AuditNext(ctx, "bola")
	id := r["id"].(int64)
	far, near, lng := r["lat_e6"].(int64)+2000, r["lat_e6"].(int64)+300, float64(r["lng_e6"].(int64))/1e6
	at := func(e6 int64) *float64 { f := float64(e6) / 1e6; return &f }
	for words, l := range map[string]AuditLook{
		"choose one":        {Verdict: "yes", Proof: "visit", Note: good.Note},
		"rests on":          {Verdict: "right", Proof: "google maps", Note: good.Note},
		"without proof":     {Verdict: "right", Proof: "none", Note: good.Note},
		"what you saw":      {Verdict: "right", Proof: "visit", Note: "ok"},
		"metres from":       {Verdict: "right", Proof: "visit", Note: good.Note, Lat: at(far), Lng: &lng},
		"the whole":         {Verdict: "right", Proof: "visit", Note: good.Note, Lat: at(near)},
		"look swapped":      {Verdict: "near", Proof: "visit", Note: good.Note, Lat: &lng, Lng: at(near)},
		"outside Nigeria":   {Verdict: "near", Proof: "visit", Note: good.Note, Lat: at(51_500_000), Lng: at(-100_000)},
		"no position":       {Verdict: "near", Proof: "visit", Note: good.Note, Lat: at(0), Lng: at(0)},
		"without proof the": {Verdict: "place", Proof: "none", Note: good.Note},
	} {
		no(t, g.AnswerAudit(ctx, "bola", id, l), words)
	}
	nan := math.NaN()
	no(t, g.AnswerAudit(ctx, "bola", id, AuditLook{Verdict: "near", Proof: "visit", Note: good.Note, Lat: &nan, Lng: &nan}), "no position")
	if err := g.AnswerAudit(ctx, "bola", id, AuditLook{Verdict: "right", Proof: "visit", Note: good.Note, Lat: at(near), Lng: &lng}); err != nil {
		t.Fatal(err)
	}
	no(t, g.AnswerAudit(ctx, "bola", id, good), "someone else") // once
	if _, err := g.DB.Exec(`UPDATE map_audit_looks SET verdict='near'`); err == nil {
		t.Error("an answer was changed")
	}

	// Kept for one person for 45 minutes, then back in line. One left to
	// someone else never comes back.
	r, _ = g.AuditNext(ctx, "bola")
	*now = now.Add(46 * time.Minute)
	no(t, g.AnswerAudit(ctx, "bola", r["id"].(int64), good), "back in line")
	r, _ = g.AuditNext(ctx, "bola")
	no(t, g.PassAudit(ctx, "bola", r["id"].(int64), "tired"), "say why")
	if err := g.PassAudit(ctx, "bola", r["id"].(int64), "know"); err != nil {
		t.Fatal(err)
	}
	if n, _ := g.AuditNext(ctx, "bola"); n == nil || n["id"] == r["id"] {
		t.Error("the one passed on came back", n)
	}
	// The log says that someone looked, never what they said.
	if n := count(t, g, `SELECT count(*) FROM audit WHERE action LIKE 'map_audit_look' AND (details LIKE '%right%' OR hotel_id!=0)`); n != 0 {
		t.Error("the log gives an answer away")
	}
}

// Two agree, or a third decides; all that isn't shown right counts as not
// right; nobody sees how it goes before the end; the file has no names.
func TestAuditIsSettledAndCounted(t *testing.T) {
	g, _ := auditTown(t, 5)
	id, err := g.StartAudit(ctx, "owner", NewAudit{Size: 5, Purpose: why})
	if err != nil {
		t.Fatal(err)
	}
	say(t, g, "bola", "right") // 1: right, right
	say(t, g, "bola", "place") // 2: two kinds of wrong
	say(t, g, "bola", "right") // 3: right, near, right
	say(t, g, "bola", "right") // 4: right, can't tell, near: three answers
	say(t, g, "bola", "cannot")
	for _, v := range []string{"right", "street", "near", "cannot", "no_proof"} {
		say(t, g, "kemi", v)
	}
	if r, _ := g.AuditNext(ctx, "bola"); r != nil {
		t.Error("bola was given one twice", r)
	}
	if say(t, g, "tunde", "right") != 3 || say(t, g, "tunde", "near") != 4 || say(t, g, "tunde", "right") != 0 {
		t.Error("the third person gets the two that differ, and nothing else")
	}
	l, _ := g.Audits(ctx, "bola")
	open := l["rows"].([]Row)[0]
	if open["result"].(*AuditResult) != nil || open["decided"] != int64(5) || open["mine"] != int64(5) {
		t.Errorf("an open audit says how it goes: %+v", open)
	}
	if f, err := g.AuditFaults(ctx, id); err != nil || len(f) != 0 {
		t.Error("an open audit lists its faults", f, err)
	}
	no(t, g.WriteAudit(ctx, &bytes.Buffer{}, id), "still open")

	_, err = g.FinishAudit(ctx, "owner", id, "", false)
	no(t, err, "who looked")
	r, err := g.FinishAudit(ctx, "owner", id, "Bola, Kemi and Tunde, who placed none of them", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Right != 2 || r.Wrong != 1 || r.Unclear != 2 || r.Unlooked != 0 || r.WrongPlace != 1 || r.Two != 5 || r.Agreed != 3 || r.Reviewers != 3 || r.Kinds["place"] != 1 || r.Shows99 || !strings.Contains(r.Why, "299") {
		t.Errorf("%+v", r)
	}
	_, err = g.FinishAudit(ctx, "owner", id, "Bola, Kemi and Tunde, who placed none of them", false)
	no(t, err, "finished already")
	if _, err := g.DB.Exec(`UPDATE map_audits SET result='{}'`); err == nil {
		t.Error("the result was changed")
	}
	if f, err := g.AuditFaults(ctx, id); err != nil || len(f) != 3 || f[0]["answer"] != "wrong" || f[0]["still"] != int64(1) {
		t.Error("faults to put right", f, err)
	}
	var b bytes.Buffer
	if err := g.WriteAudit(ctx, &b, id); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil || len(rows) != 13 { // 5+5+2 looks and the headings
		t.Fatal(len(rows), err)
	}
	for _, r := range rows {
		if s := strings.Join(r, ","); strings.Contains(s, "bola") || strings.Contains(s, "ada") || strings.Contains(s, "Stood") {
			t.Fatal("a person's name or note is in the file:", s)
		}
	}
}

// finished writes a whole audit's answers at once, wrong of them wrong.
func finished(t *testing.T, g *Store, id int64, size, wrong int) AuditResult {
	t.Helper()
	tx, err := g.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"bola", "kemi"} {
		if _, err := tx.Exec(`INSERT INTO map_audit_looks(item_id,who,verdict,proof,note,created_at) SELECT id,?,CASE WHEN n<=? THEN 'near' ELSE 'right' END,'visit','seen','x' FROM map_audit_items WHERE audit_id=?`, who, wrong, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`UPDATE map_audit_items SET answer=CASE WHEN n<=? THEN 'wrong' ELSE 'right' END WHERE audit_id=? AND n<=?`, wrong, id, size); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r, err := g.FinishAudit(ctx, "owner", id, "Bola and Kemi, who placed none of them", true)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// 99% is said only when the numbers carry it, for the positions of that day,
// and stops by itself.
func TestTheClaimHoldsOnlyWhileItIsTrue(t *testing.T) {
	g, now := auditTown(t, 500)
	claim := func() Certificate {
		t.Helper()
		c, err := g.Certified(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	denied := func(words string) {
		t.Helper()
		if c := claim(); c.Holds || !strings.Contains(strings.Join(c.Reasons, "|"), words) {
			t.Errorf("want no claim because of %q: %+v", words, c)
		}
	}
	denied("Nobody knows yet")
	audit := func(size, decided, wrong int) AuditResult {
		t.Helper()
		*now = now.Add(time.Hour)
		id, err := g.StartAudit(ctx, "owner", NewAudit{Size: size, Purpose: why, Again: true})
		if err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Hour)
		return finished(t, g, id, decided, wrong)
	}
	if r := audit(298, 298, 0); r.Shows99 {
		t.Error("298 of 298 is one too few")
	}
	denied("too few")
	if r := audit(299, 298, 0); r.Shows99 || r.Unlooked != 1 { // one nobody looked at
		t.Errorf("a missing look was forgiven: %+v", r)
	}
	if r := audit(299, 299, 1); r.Shows99 || r.Needed != 473 {
		t.Errorf("one wrong in 299: %+v", r)
	}
	denied("473")
	if r := audit(473, 473, 1); !r.Shows99 {
		t.Errorf("one wrong in 473 shows it: %+v", r)
	}
	if c := claim(); !c.Holds || c.Exact != 500 || c.Public != 502 || c.New != 0 {
		t.Fatalf("%+v", c)
	}
	// 26 of 500 placed since: more than 5 in 100 it says nothing about.
	stamp := now.Add(time.Minute).Format(time.RFC3339)
	g.DB.Exec(`UPDATE pins SET decided_at=? WHERE hotel_id<=25`, stamp)
	if c := claim(); !c.Holds || c.New != 25 {
		t.Fatalf("5 in 100: %+v", c)
	}
	g.DB.Exec(`UPDATE pins SET decided_at=? WHERE hotel_id<=26`, stamp)
	denied("no longer speaks")
	g.DB.Exec(`UPDATE pins SET decided_at='2026-12-01T10:00:00Z'`)
	// A newer audit that went badly takes its place, however good the old one.
	was := *now
	*now = now.Add(auditFor + time.Minute)
	denied("six months")
	*now = was
	if !claim().Holds {
		t.Fatal("it should hold again")
	}
	// Given up after a good one: no quiet way out of a bad draw.
	*now = now.Add(time.Hour)
	id, _ := g.StartAudit(ctx, "owner", NewAudit{Size: 299, Purpose: why, Again: true})
	if err := g.GiveUpAudit(ctx, "owner", id, "It did not look good after the first hundred"); err != nil {
		t.Fatal(err)
	}
	denied("given up")
	audit(299, 299, 0)
	if !claim().Holds {
		t.Errorf("a new good audit: %+v", claim())
	}
	audit(299, 299, 3)
	denied("3 of 299")
}

// Six people at once: no position gets more looks than it needs, nobody
// looks twice, and every one is decided.
func TestAuditByManyAtOnce(t *testing.T) {
	g, _ := auditTown(t, 30)
	if _, err := g.StartAudit(ctx, "owner", NewAudit{Size: 30, Purpose: why}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for p := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			who := fmt.Sprint("p", p)
			for range 200 {
				r, err := g.AuditNext(ctx, who)
				if err != nil {
					t.Error(err)
					return
				}
				if r == nil {
					return
				}
				v := "right"
				if (r["id"].(int64)+int64(p))%4 == 0 {
					v = "near"
				}
				if err := g.AnswerAudit(ctx, who, r["id"].(int64), AuditLook{Verdict: v, Proof: "call", Note: "The manager described the gate"}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	for { // those that differ after everyone else had stopped
		if say(t, g, "p7", "right")+say(t, g, "p8", "right") == 0 {
			break
		}
	}
	if n := count(t, g, `SELECT count(*) FROM map_audit_items WHERE answer=''`); n != 0 {
		t.Error(n, "not decided")
	}
	if n := count(t, g, `SELECT count(*) FROM (SELECT count(*) n,count(DISTINCT verdict) k FROM map_audit_looks GROUP BY item_id) WHERE n>3 OR n=3 AND k=1 OR n<2`); n != 0 {
		t.Error(n, "positions with too many or too few looks")
	}
}
