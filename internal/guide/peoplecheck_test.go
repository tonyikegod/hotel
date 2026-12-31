package guide

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// The people's test can't be passed by a file that is too small, by one
// person's questions, or by a search that is often wrong.
func TestPeopleJudgeSearch(t *testing.T) {
	g, ctx := many(t, 740), context.Background()
	read := func(text string) (PeopleSet, error) { return g.ReadPeople(ctx, strings.NewReader(text)) }
	for text, why := range map[string]string{
		"":                                                             "empty",
		"question,hotel\nx,1\n":                                        "writer",
		"writer,hotel\na,1\n":                                          "question",
		"question,writer,hotel\nx,,1\n":                                "who wrote it",
		"question,writer,hotel\nx,a,0\n":                               "numbers",
		"question,writer,hotel\nx,a,999999\n":                          "no public hotel",
		"question,writer,hotel,place\nx,a,1,Lagos\n":                   "one right answer",
		"question,writer,hotel,place\nx,a,,\n":                         "one right answer",
		"question,writer,place\nx,a,Ghana/Accra\n":                     "State/Town",
		"question,writer,place,has\nx,a,Lagos,helipad\n":               "has",
		"question,writer,expect\nx,a,magic\n":                          "ask or nothing",
		"question,writer,expect\nx,a,ask\nX!,b,ask\n":                  "same question",
		"question,writer,hotel,has\nPalm Hotel,a,1,pool\n":             "goes with a place",
		"question,writer,place,expect\nhotels,a,Lagos,nothing\n":       "one right answer",
		"question,writer,place\n\"hotels in \"\"Lagos,a,Lagos/Ikeja\n": "CSV",
	} {
		if _, err := read(text); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%q: %v, want %q", text, err, why)
		}
	}
	// 360 right questions by two people about every state.
	var b strings.Builder
	b.WriteString("\ufeffQuestion,Writer,Hotel,Place,Has,Expect\n")
	rows, err := g.rows(ctx, `SELECT id,name,city,state FROM hotels ORDER BY id LIMIT 360`)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range rows {
		fmt.Fprintf(&b, "%s %s,%s,%d,,,\n", r["name"], r["city"], []string{"Ada", "Tunde"}[i%2], r["id"])
	}
	good := b.String()
	score := func(text string, ask Asker) (PeopleReport, string) {
		t.Helper()
		set, err := read(text)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := g.ScorePeople(ctx, set, ask)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		WritePeople(&out, rep, false)
		return rep, out.String()
	}
	rep, said := score(good, g.AskAsPage())
	if rep.All.OK != 360 || len(rep.Lacks) != 0 || !strings.Contains(said, "show that at least 99") {
		t.Error(said, rep.Misses)
	}
	// Three wrong answers are too many to say 99% from 360.
	n := 0
	rep, said = score(good, func(ctx context.Context, q string, size int) (Listing, error) {
		if n++; n <= 3 {
			return Listing{}, nil
		}
		return g.AskAsPage()(ctx, q, size)
	})
	if rep.All.OK != 357 || !strings.Contains(said, "NOT show 99%") || strings.Contains(said, "What went wrong") || len(rep.Misses) != 3 {
		t.Error(said)
	}
	if _, said := score(strings.ReplaceAll(good, "Tunde", "Ada"), g.AskAsPage()); !strings.Contains(said, "two people") {
		t.Error(said)
	}
	if _, said := score(strings.Join(strings.Split(good, "\n")[:200], "\n"), g.AskAsPage()); !strings.Contains(said, "at least 300") {
		t.Error(said)
	}
	a, _ := read(good)
	c, _ := read(good + " ")
	if a.Seal == "" || a.Seal == c.Seal {
		t.Error("the seal doesn't change with the file")
	}
	// Places, what isn't there, and dates in the question.
	rep, said = score("question,writer,place,expect\nhotels in kano for 2 people tomorrow under 30k,a,Kano,\nhotels in Kano,b,Lagos,\nhotels in Wakanda,b,,nothing\nhotels in Lagos or Kano,b,,ask\n", g.AskAsPage())
	if rep.All.OK != 3 || rep.All.WrongState == 0 || !strings.Contains(said, "of another state") {
		t.Error(said, rep.Misses)
	}
}
