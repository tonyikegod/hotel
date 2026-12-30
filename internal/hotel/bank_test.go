package hotel

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReadBankFile(t *testing.T) {
	for name, x := range map[string]struct {
		text     string
		want     string // date kobo reference details, one line each
		opening  int64
		balances bool
		problem  string
	}{
		"debit and credit, day first, commas in amounts": {
			"GRAND VIEW HOTEL LTD\nAccount,0123456789\n\nTrans Date,Value Date,Reference,Narration,Debit,Credit,Balance\n,,,Opening Balance,,,\"1,000,000.00\"\n" +
				"01/12/2026,02/12/2026,FT001,\"NIP FROM ADA OBI, BK-9B2FH7\",,\"25,000.50\",\"1,025,000.50\"\n03/12/2026,03/12/2026,FT002,DIESEL,\"5,000.00\",,\"1,020,000.50\"\nTotal,,,,\"5,000.00\",\"25,000.50\",\n",
			"2026-12-01 2500050 FT001 NIP FROM ADA OBI, BK-9B2FH7\n2026-12-03 -500000 FT002 DIESEL\n", 1_000_000_00, true, ""},
		"newest first": {
			"Date,Details,Money In,Money Out,Balance\n03-Dec-2026,Diesel,,5000,95000\n02-Dec-2026,Guest,10000,,100000\n",
			"2026-12-03 -500000  Diesel\n2026-12-02 1000000  Guest\n", 90_000_00, true, ""},
		"one amount, a time of day, semicolons": {
			"\uFEFFDate;Ref;Amount\n2026-12-01 14:05;A1;(1,500.00)\n2026-12-01T09:00:00;A2;2500\n", "2026-12-01 -150000 A1 \n2026-12-01 250000 A2 \n", 0, false, ""},
		"month first is not guessed":      {"Date,Amount\n12/31/2026,500\n", "", 0, false, "day first"},
		"dollars":                         {"Date,Currency,Amount\n31/12/2026,USD,500\n", "", 0, false, "only naira"},
		"not a number":                    {"Date,Amount\n31/12/2026,5OO\n", "", 0, false, "amount can't be read"},
		"a comma for kobo is not guessed": {"Date;Amount\n31/12/2026;1500,00\n", "", 0, false, "amount can't be read"},
		"both sides":                      {"Date,Debit,Credit\n31/12/2026,5,5\n", "", 0, false, "both filled in"},
		"a missing row":                   {"Date,Amount,Balance\n1/12/2026,5,105\n2/12/2026,5,115\n", "2026-12-01 500  \n2026-12-02 500  \n", 0, false, "row may be missing"},
		"no headings":                     {"1/12/2026,5\n", "", 0, false, "headings"},
		"empty":                           {"Date,Amount\n", "", 0, false, "no movements"},
		"not text":                        {"Date,Amount\n\x00\x01", "", 0, false, "plain text"},
		"too big":                         {strings.Repeat("x", maxBankFile+1), "", 0, false, "too large"},
		"too many rows":                   {"Date,Amount\n" + strings.Repeat("1/12/2026,5\n", maxBankRows+1), "", 0, false, "more than 5000 rows"},
	} {
		f, err := ReadBankFile(x.text)
		var got strings.Builder
		for _, l := range f.Lines {
			got.WriteString(l.Date + " " + strconv.FormatInt(l.Kobo, 10) + " " + l.Reference + " " + l.Details + "\n")
		}
		problem := ""
		if err != nil {
			problem = err.Error()
		} else if f.Bad > 0 {
			problem = f.Errors[0].Problem
		}
		if got.String() != x.want || f.Balances != x.balances || f.OpeningKobo != x.opening || !strings.Contains(problem, x.problem) || x.problem == "" && problem != "" {
			t.Errorf("%s: got %q, balances %v, opening %d, problem %q", name, got.String(), f.Balances, f.OpeningKobo, problem)
		}
	}
}

type bankWorld struct {
	*testing.T
	h *Hotel
	c *clock
}

func (w bankWorld) pay(ref string, kobo int64, slip string) int64 {
	w.Helper()
	f, err := w.h.AddFolioLine(context.Background(), ref, FolioLine{Kind: "payment", Method: "transfer", AmountKobo: kobo, Reference: slip}, accountant)
	if err != nil {
		w.Fatal(err)
	}
	return f.Lines[len(f.Lines)-1].ID
}

func (w bankWorld) add(from, to string, opening, closing int64, rows string) (BankCheck, error) {
	return w.h.AddBankStatement(context.Background(), NewStatement{Account: "transfer", From: from, To: to, OpeningKobo: opening, ClosingKobo: closing,
		FileName: "dec.csv", Text: "Date,Ref,Details,Amount\n" + rows}, accountant)
}

func (w bankWorld) must(c BankCheck, err error) BankCheck {
	w.Helper()
	if err != nil {
		w.Fatal(err)
	}
	return c
}

func (w bankWorld) refused(err error, words string) {
	w.Helper()
	if err == nil || CodeOf(err) == "" || !strings.Contains(err.Error(), words) {
		w.Errorf("want a refusal with %q, got %v", words, err)
	}
}

// A hotel's December: guests' transfers, one settlement for two payments, a
// charge the books didn't have, money still on its way, and January after it.
func TestBankStatementAgainstTheBooks(t *testing.T) {
	ctx := context.Background()
	w := bankWorld{t, nil, &clock{time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	w.h = newTestHotel(t, w.c)
	h := w.h
	seed(t, h, "101", "102")
	postJournal(t, h, "opening", "2026-12-01", "Old books", "transfer", 1_000_000_00, "std:capital", -1_000_000_00)
	rooms, _ := h.ListRooms(ctx)
	book := func(i int) string {
		b, err := h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[i].ID, CheckIn: "2026-12-01", CheckOut: "2026-12-20", Guest: guest})
		if err != nil {
			t.Fatal(err)
		}
		return b.Ref
	}
	one, two := book(0), book(1)
	w.pay(one, 25_000_00, "NIP00012345")
	w.pay(two, 40_000_00, "")
	w.c.advance(2 * 24 * time.Hour) // 3 December
	w.pay(one, 10_000_00, "")
	w.pay(two, 10_000_00, "")
	w.pay(one, 7_000_00, "")
	w.pay(two, 8_000_00, "")
	w.c.t = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	late := w.pay(two, 30_000_00, "NIP00099999") // the bank has it in January
	journals := func() (n int) {
		h.db.QueryRow(`SELECT count(*) FROM journals`).Scan(&n)
		return n
	}
	posted := journals()

	rows := "1/12/2026,NIP00012345,NIP FROM ADA,25000\n2/12/2026,FT77,TRF " + two + ",40000\n3/12/2026,FT78,TRANSFER,10000\n4/12/2026,FT79,BULK,15000\n31/12/2026,,SMS AND ACCOUNT FEES,-450.50\n"
	const from, to, closing = "2026-12-01", "2027-01-01", int64(1_089_549_50)
	_, err := w.add(from, to, 1_000_000_00, closing+1, rows)
	w.refused(err, "doesn't add up")
	_, err = w.add("2026-12-02", to, 1_000_000_00, closing, rows)
	w.refused(err, "outside the dates")
	_, err = w.add(from, "2027-01-05", 1_000_000_00, closing, rows)
	w.refused(err, "after today")
	_, err = h.AddBankStatement(ctx, NewStatement{Account: "cash", From: from, To: to, OpeningKobo: 1_000_000_00, ClosingKobo: closing, Text: "Date,Ref,Details,Amount\n" + rows}, accountant)
	w.refused(err, "choose the bank account")

	c := w.must(w.add(from, to, 1_000_000_00, closing, rows))
	if len(c.Rows) != 5 || c.OpenRows != 5 || c.CanAgree {
		t.Fatalf("%+v", c)
	}
	if !c.Rows[0].Sure || !c.Rows[1].Sure || c.Rows[0].Offer == "" { // a slip number, a booking code
		t.Errorf("the references weren't seen: %+v", c.Rows[:2])
	}
	if c.Rows[2].Offer != "" || c.Rows[2].Several != 2 { // two guests paid ₦10,000 that day
		t.Errorf("an unclear line was given an answer: %+v", c.Rows[2])
	}
	if c.Rows[4].Offer != "" {
		t.Errorf("a charge the books don't have was given an answer: %+v", c.Rows[4])
	}
	_, err = w.add(from, to, 1_000_000_00, closing, rows)
	w.refused(err, "here already")
	_, err = h.AgreeBankStatement(ctx, c.ID, accountant)
	w.refused(err, "aren't matched")

	source := func(kobo int64, n int) string {
		for _, e := range c.Entries {
			if e.Kobo == kobo {
				if n--; n < 0 {
					return e.Source
				}
			}
		}
		t.Fatal("no entry of", kobo)
		return ""
	}
	match := func(line int, sources ...string) (BankCheck, error) {
		var p []BankPair
		for _, s := range sources {
			p = append(p, BankPair{c.Rows[line].ID, s})
		}
		return h.MatchBankLines(ctx, c.ID, p, accountant)
	}
	_, err = match(4, source(25_000_00, 0))
	w.refused(err, "money in and the other money out")
	_, err = match(0, "payment:999")
	w.refused(err, "no longer in the books")
	_, err = match(0, c.Rows[0].Offer, c.Rows[1].Offer)
	w.refused(err, "matched already") // nothing of a refused request stays
	c = w.must(h.BankStatement(ctx, c.ID))
	if c.OpenRows != 5 {
		t.Fatal("half a match was kept")
	}
	bulk := []string{source(7_000_00, 0), source(8_000_00, 0)}
	c = w.must(match(3, bulk[0]))
	if c.Rows[3].Left != 8_000_00 || c.OpenRows != 5 { // part of it
		t.Fatalf("%+v", c.Rows[3])
	}
	c = w.must(match(3, bulk[1]))
	c = w.must(match(0, c.Rows[0].Offer))
	c = w.must(match(1, c.Rows[1].Offer))
	c = w.must(match(2, source(10_000_00, 0)))
	if c.OpenRows != 1 || c.CanAgree {
		t.Fatalf("%+v", c)
	}
	// The charge is written like any other journal; matching writes nothing.
	if journals() != posted {
		t.Fatal("matching posted something")
	}
	postJournal(t, h, "transfer", "2026-12-31", "Bank fees", "exp:bank charges", 450_50, "transfer", -450_50)
	c = w.must(h.BankStatement(ctx, c.ID))
	c = w.must(match(4, c.Rows[4].Offer))
	// Two payments the bank doesn't have: December's last and one ₦10,000.
	if !c.CanAgree || c.WaitingNow != 40_000_00 || c.UnexplainedKobo != 0 || c.BooksNow != closing+40_000_00 || len(c.Entries) != 2 {
		t.Fatalf("%+v", c)
	}
	c = w.must(h.UnmatchBankLine(ctx, c.ID, c.Rows[2].ID))
	if c.CanAgree || c.OpenRows != 1 {
		t.Fatal("still agreed after a match was taken back")
	}
	c = w.must(match(2, source(10_000_00, 1)))
	_, err = w.add(to, "2027-01-02", closing, closing, "1/1/2027,,X,5\n1/1/2027,,X,-5\n")
	w.refused(err, "after today")
	c = w.must(h.AgreeBankStatement(ctx, c.ID, owner))
	if c.Status != "agreed" || c.AgreedName != "Owner" || c.BooksKobo != closing+40_000_00 || c.WaitingKobo != 40_000_00 {
		t.Fatalf("%+v", c.BankStatement)
	}
	_, err = h.UnmatchBankLine(ctx, c.ID, c.Rows[0].ID)
	w.refused(err, "finished")
	for _, q := range []string{`UPDATE bank_statements SET closing_kobo = 1`, `UPDATE bank_lines SET kobo = 1`, `UPDATE bank_matches SET kobo = 1`, `UPDATE bank_statements SET status = 'open'`} {
		if _, err := h.db.Exec(q); err == nil {
			t.Error("the database allowed", q)
		}
	}

	// The VPS copy, and a new computer made from it, have the whole check.
	copyDB, fresh := newTestHotel(t, w.c), newTestHotel(t, w.c)
	list, err := h.ChangesAfter(ctx, 0, 10000)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // sent twice
		if _, err := copyDB.ApplyChanges(ctx, list); err != nil {
			t.Fatal(err)
		}
	}
	snap, last, err := copyDB.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.Restore(ctx, snap, last); err != nil {
		t.Fatal(err)
	}
	for _, o := range []*Hotel{copyDB, fresh} {
		x := w.must(o.BankStatement(ctx, c.ID))
		if x.Status != "agreed" || x.OpenRows != 0 || x.UnexplainedKobo != 0 || x.WaitingNow != 40_000_00 || x.Gone != 0 {
			t.Fatalf("the copy differs: %+v", x)
		}
	}

	// January: it goes on from there, and December's payment arrives.
	w.c.t = time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	_, err = w.add("2027-01-02", "2027-01-08", closing, closing+30_000_00, "2/1/2027,NIP00099999,,30000\n")
	w.refused(err, "has to start on 1 Jan 2027")
	_, err = w.add(to, "2027-01-08", closing+1, closing+30_000_01, "2/1/2027,NIP00099999,,30000\n")
	w.refused(err, "open with the same")
	jan := w.must(w.add(to, "2027-01-08", closing, closing+30_000_00, "2/1/2027,NIP00099999,,30000\n"))
	if !jan.Rows[0].Sure {
		t.Fatalf("%+v", jan.Rows[0])
	}
	jan = w.must(h.MatchBankLines(ctx, jan.ID, []BankPair{{jan.Rows[0].ID, jan.Rows[0].Offer}}, accountant))
	if !jan.CanAgree || jan.WaitingNow != 10_000_00 {
		t.Fatalf("%+v", jan)
	}
	_, err = h.UndoBankStatement(ctx, c.ID, "wrong file")
	w.refused(err, "later statement")

	// The desk voids that payment: the bank still has the money.
	if _, err := h.VoidFolioLine(ctx, two, late, "typed twice", accountant); err != nil {
		t.Fatal(err)
	}
	jan = w.must(h.BankStatement(ctx, jan.ID))
	if jan.CanAgree || jan.Gone != 1 || !jan.Rows[0].Matches[0].Gone {
		t.Fatalf("a voided payment still counts: %+v", jan)
	}
	_, err = h.AgreeBankStatement(ctx, jan.ID, owner)
	w.refused(err, "books changed")

	// Undone, the same file may come in again and its entries are free.
	if _, err := h.UndoBankStatement(ctx, jan.ID, ""); err == nil {
		t.Error("undone without a reason")
	}
	if _, err := h.UndoBankStatement(ctx, jan.ID, "payment voided"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.UndoBankStatement(ctx, c.ID, "start again"); err != nil {
		t.Fatal(err)
	}
	c = w.must(w.add(from, to, 1_000_000_00, closing, rows))
	if c.OpenRows != 5 || !c.Rows[0].Sure {
		t.Fatal("undoing kept the matches")
	}
}

// Two people match the same payment at once: one of them is told.
func TestBankMatchRace(t *testing.T) {
	ctx := context.Background()
	w := bankWorld{t, nil, &clock{time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}}
	w.h = newTestHotel(t, w.c)
	seed(t, w.h, "101")
	rooms, _ := w.h.ListRooms(ctx)
	b, err := w.h.CreateDeskBooking(ctx, DeskBooking{RoomID: rooms[0].ID, CheckIn: "2026-12-10", CheckOut: "2026-12-12", Guest: guest})
	if err != nil {
		t.Fatal(err)
	}
	w.pay(b.Ref, 5_000_00, "")
	c := w.must(w.add("2026-12-10", "2026-12-11", 0, 10_000_00, "10/12/2026,,A,5000\n10/12/2026,,B,5000\n"))
	if c.Rows[0].Offer != "" || c.Rows[1].Offer != "" { // one entry, two lines
		t.Errorf("one payment was offered twice: %+v", c.Rows)
	}
	done := make(chan error, 2)
	for i := range 2 {
		go func() {
			_, err := w.h.MatchBankLines(ctx, c.ID, []BankPair{{c.Rows[i].ID, c.Entries[0].Source}}, accountant)
			done <- err
		}()
	}
	a, z := <-done, <-done
	if (a == nil) == (z == nil) {
		t.Fatalf("one of the two must be refused: %v, %v", a, z)
	}
	var n, kobo int64
	w.h.db.QueryRow(`SELECT count(*), sum(kobo) FROM bank_matches`).Scan(&n, &kobo)
	if n != 1 || kobo != 5_000_00 {
		t.Fatal(n, kobo)
	}
	if err := w.h.write(ctx, func(tx *sql.Tx) error {
		s, err := oneStatement(tx, c.ID)
		if err == nil && s.Lines != 2 {
			t.Error(s)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSameReference(t *testing.T) {
	entry := BankEntry{Ref: "BK-PXFCCV", Memo: "Transfer received, BK-PXFCCV, NIP00012345, by Ngozi"}
	for _, x := range []struct {
		ref, details string
		want         bool
	}{
		{"NIP00012345", "", true},
		{"", "TRF/bk pxfccv/ADA", true},
		{"", "NIP 00012345 ADA OBI", true},
		{"TRANSFER", "TRANSFER RECEIVED", false},
		{"RECEIVED", "NGOZI", false},
		{"12345", "", false},
		{"FT900", "BK-AAAAAA", false},
	} {
		if got := sameReference(BankLine{Reference: x.ref, Details: x.details}, entry); got != x.want {
			t.Errorf("%q %q: %v", x.ref, x.details, got)
		}
	}
}
