package cloud

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Every move from every state (T188): nothing is possible that isn't written
// here, and a closed request takes only private notes.
func TestHelpMoves(t *testing.T) {
	want := map[string]string{
		"waiting_hotel guest wrote": "waiting_hotel", "looking guest wrote": "waiting_hotel", "waiting_guest guest wrote": "waiting_hotel", "resolved guest wrote": "waiting_hotel",
		"waiting_hotel guest solved": "closed", "looking guest solved": "closed", "waiting_guest guest solved": "closed", "resolved guest solved": "closed",
		"waiting_hotel guest ghms_asked": "waiting_hotel", "looking guest ghms_asked": "looking",
		"waiting_hotel hotel looking": "looking",
		"waiting_hotel hotel wrote":   "waiting_guest", "looking hotel wrote": "waiting_guest", "waiting_guest hotel wrote": "waiting_guest", "resolved hotel wrote": "waiting_guest",
		"waiting_hotel hotel resolved": "resolved", "looking hotel resolved": "resolved", "waiting_guest hotel resolved": "resolved",
	}
	for _, from := range []string{"waiting_hotel", "looking", "waiting_guest", "resolved", "closed"} {
		for _, who := range []string{"guest", "hotel", "ghms"} {
			for _, do := range []string{"wrote", "solved", "ghms_asked", "looking", "resolved", "asked", "note", "", "refund"} {
				next, ok := helpNext(from, who, do, do == "note")
				w, may := want[from+" "+strings.Replace(who, "ghms", "hotel", 1)+" "+do]
				if do == "note" {
					w, may = from, who != "guest"
				}
				if ok != may || ok && next != w {
					t.Errorf("%s: %s %q gives %q %v, want %q %v", from, who, do, next, ok, w, may)
				}
			}
		}
	}
}

func TestHelpWordsAreCleaned(t *testing.T) {
	for in, want := range map[string]string{
		"My card is 4242 4242 4242 4242, thanks": "My card is [card number removed], thanks",
		"5555-5555-5555-4444":                    "[card number removed]",
		"Call 0803 123 4567 or +2348031234567":   "Call 0803 123 4567 or +2348031234567",
		"Ref 1234567890123456":                   "Ref 1234567890123456", // not a card number
		"line one\r\nline two\x00\u202e":         "line one\nline two",
		"  \n ":                                  "",
	} {
		if got, err := cleanHelp(in); err != nil || got != want {
			t.Errorf("%q became %q (%v), want %q", in, got, err, want)
		}
	}
	if _, err := cleanHelp(strings.Repeat("ọ", helpWords+1)); err == nil {
		t.Error("too long")
	}
	if _, err := cleanHelp(strings.Repeat("ọ", helpWords)); err != nil {
		t.Error("letters are counted, not bytes:", err)
	}
}

func helpRow(t *testing.T, s *Server, tenant int64, i int, status, due string) int64 {
	t.Helper()
	res, err := s.control.db.Exec(`INSERT INTO guest_help(code,tenant_id,booking_ref,about,status,due_at,created_at,updated_at) VALUES(?,?,?,'other',?,?,?,?)`,
		fmt.Sprintf("HR-%06d", i), tenant, fmt.Sprintf("BK-%06d", i/3), status, due, stamp(s.now()), stamp(s.now()))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

// The answer and the message that tells the guest are one step: when the
// message can't be written, there is no answer either, so a crash between
// the two leaves neither (and never an answer nobody hears of).
func TestHelpAnswerAndMessageAreOneStep(t *testing.T) {
	s, _ := consoleServer(t)
	ctx := context.Background()
	id := helpRow(t, s, 1, 1, "waiting_hotel", stamp(s.now()))
	r, err := s.scanHelp(s.control.db.QueryRow(`SELECT `+helpCols+` FROM guest_help r WHERE id=?`, id))
	if err != nil {
		t.Fatal(err)
	}
	m := helpMove{who: "hotel", Do: "wrote", Once: "once-0001"}
	write := func(also func(*sql.Tx) error) (bool, error) {
		return s.writeHelp(ctx, r, m, "Come from 2pm", "waiting_guest", stamp(s.now()), "", stamp(s.now()), "", false, false, "", false, also)
	}
	if ok, err := write(func(tx *sql.Tx) error {
		if err := s.guests.put(ctx, tx, guestJob{tenant: 1, purpose: "help", booking: r.Ref, dedupe: "help|x", SMS: "x"}); err != nil {
			t.Fatal(err)
		}
		return errors.New("the power went")
	}); ok || err == nil {
		t.Fatal("it should have failed")
	}
	var status string
	var lines, waiting int
	s.control.db.QueryRow(`SELECT status,(SELECT count(*) FROM guest_help_log),(SELECT count(*) FROM guest_outbox WHERE dedupe='help|x') FROM guest_help WHERE id=?`, id).Scan(&status, &lines, &waiting)
	if status != "waiting_hotel" || lines != 0 || waiting != 0 {
		t.Fatalf("half of it stayed: %s, %d lines, %d messages", status, lines, waiting)
	}
	if ok, err := write(func(tx *sql.Tx) error { return nil }); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, err := write(func(tx *sql.Tx) error { return nil }); ok || err != nil {
		t.Fatal("an old revision was accepted", ok, err)
	}
}

// 10,000 requests: each list reads its own index and one page.
func TestHelpListsStayQuick(t *testing.T) {
	s, _ := consoleServer(t)
	tx, _ := s.control.db.Begin()
	for i := range 10000 {
		if _, err := tx.Exec(`INSERT INTO guest_help(code,tenant_id,booking_ref,about,status,platform,due_at,created_at,updated_at) VALUES(?,?,?,'other',?,?,?,?,?)`,
			fmt.Sprintf("HR-%06d", i), 1+i%50, fmt.Sprintf("BK-%06d", i/3), []string{"waiting_hotel", "looking", "waiting_guest", "resolved", "closed"}[i%5], i%100 == 0, stamp(s.now()), stamp(s.now()), stamp(s.now())); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM guest_help WHERE tenant_id=1 AND status IN ('waiting_hotel','looking')`,
		`SELECT ` + helpCols + ` FROM guest_help r WHERE r.tenant_id=1 AND r.status IN ('waiting_hotel','looking','waiting_guest') ORDER BY r.status='waiting_guest',r.due_at,r.id LIMIT 20`,
		`SELECT ` + helpCols + ` FROM guest_help r WHERE r.tenant_id=1 AND r.booking_ref='BK-000001'`,
		`SELECT count(*) FROM guest_help WHERE platform=1 AND status IN ('waiting_hotel','looking')`,
	} {
		rows, err := s.control.db.Query(`EXPLAIN QUERY PLAN ` + q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var a, b, c int
			var how string
			rows.Scan(&a, &b, &c, &how)
			if strings.HasPrefix(how, "SCAN") && !strings.Contains(how, "INDEX") {
				t.Errorf("reads every request: %s\n%s", how, q)
			}
		}
		rows.Close()
	}
	start := time.Now()
	for range 100 {
		if _, err := s.helpList(context.Background(), `r.tenant_id=? AND r.status IN ('waiting_hotel','looking','waiting_guest') ORDER BY r.status='waiting_guest',r.due_at,r.id LIMIT 20`, 1); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("a page of one hotel's requests out of 10,000: %s", time.Since(start)/100)
}

// A very long conversation is read back a page at a time, and old words go
// only when the operator chose so, only from requests that are over (T193).
func TestLongAndOldRequests(t *testing.T) {
	s, _ := consoleServer(t)
	ctx := context.Background()
	now := time.Now()
	s.cfg.Now = func() time.Time { return now }
	add := func(code, status string, days int) (id int64) {
		at := stamp(now.AddDate(0, 0, -days))
		res, err := s.control.db.Exec(`INSERT INTO guest_help(code,tenant_id,booking_ref,about,status,created_at,updated_at) VALUES(?,1,'BK-1','other',?,?,?)`, code, status, at, at)
		if err != nil {
			t.Fatal(err)
		}
		id, _ = res.LastInsertId()
		return id
	}
	line := func(id int64, n int) {
		if _, err := s.control.db.Exec(`INSERT INTO guest_help_log(help_id,who,did,words,once,created_at) VALUES(?,'guest','wrote',?,?,?)`, id, fmt.Sprint("line ", n), fmt.Sprint("once-", n), stamp(now)); err != nil {
			t.Fatal(err)
		}
	}
	long := add("HR-LONG", "waiting_hotel", 400)
	for n := range 2*helpLogMost + 50 {
		line(long, n)
	}
	seen, before, pages := map[string]bool{}, int64(0), 0
	for {
		lines, err := s.helpLog(ctx, long, true, before)
		if err != nil {
			t.Fatal(err)
		}
		if len(lines) == 0 {
			break
		}
		if pages++; pages > 3 {
			t.Fatal("it never ends")
		}
		for _, l := range lines {
			if seen[l.Words] {
				t.Fatal("twice:", l.Words)
			}
			seen[l.Words] = true
		}
		before = lines[0].ID
	}
	if len(seen) != 2*helpLogMost+50 {
		t.Fatal("lines lost:", len(seen))
	}

	old, recent, open := add("HR-OLD", "closed", 200), add("HR-NEW", "resolved", 20), add("HR-OPEN", "waiting_guest", 400)
	for _, id := range []int64{old, recent, open} {
		line(id, 1)
	}
	kept := func(id int64) bool {
		l, err := s.helpLog(ctx, id, true, 0)
		if err != nil || len(l) == 0 {
			t.Fatal("the record itself went", err)
		}
		return l[len(l)-1].Words != ""
	}
	if n, err := s.forgetHelp(ctx); n != 0 || err != nil || !kept(old) {
		t.Fatal("nothing may go before the owner chooses", n, err)
	}
	s.cfg.HelpKeepDays = 1 // never less than a guest may still write
	if n, err := s.forgetHelp(ctx); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if kept(old) || !kept(recent) || !kept(open) || !kept(long) {
		t.Error("the wrong words went:", kept(old), kept(recent), kept(open), kept(long))
	}
}
