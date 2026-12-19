package guide

import (
	"fmt"
	"strings"
	"testing"
)

// shown gives a guide with these hotels public.
func shown(t testing.TB, list ...map[string]any) *Store {
	t.Helper()
	g := open(t)
	for i := range list {
		list[i]["hotel_id"] = i + 1
	}
	inbox(t, g, "h.json", list)
	load(t, g, "hotels", "h.json", false)
	if _, err := g.DB.Exec(`UPDATE hotels SET lifecycle='published'`); err != nil {
		t.Fatal(err)
	}
	g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	return g
}

func TestSearchForgivesSpelling(t *testing.T) {
	g := shown(t,
		map[string]any{"name": "Sheraton Lagos Hotel", "state": "Lagos", "city": "Ikeja", "address": "30 Mobolaji Bank Anthony Way"},
		map[string]any{"name": "Palm Court", "state": "Lagos", "city": "Lekki", "address": "4 Admiralty Road", "lga": "Eti-Osa"},
		map[string]any{"name": "Presidential Hotel", "state": "Rivers", "city": "Port Harcourt", "address": "Aba Road"},
		map[string]any{"name": "Garden View", "state": "Abuja", "city": "Garki", "address": "Area 11, near the market"},
		map[string]any{"name": "Market Inn", "state": "Kano", "city": "Kano", "address": "2 Palm Street"},
	)
	for q, want := range map[string]string{
		"sheraton": "Sheraton", "shereton": "Sheraton", "sheraton ikeja": "Sheraton", "SHERATTON": "Sheraton", "hsreaton": "Sheraton",
		"leki": "Palm Court", "palm court lagos": "Palm Court", "eti osa": "Palm Court", "hotels near lekki": "Palm Court",
		"presidential ph": "Presidential", "portharcourt": "Presidential", "presidental port harcort": "Presidential",
		"garden abuja": "Garden View", "garki fct": "Garden View", "area 11": "Garden View",
		"palm": "Palm Court", // in the name, before the one on Palm Street
	} {
		l, err := g.Numbered(ctx, Find{Q: q}, 1, 20)
		if err != nil || len(l.Hotels) == 0 || !strings.HasPrefix(l.Hotels[0].Name, want) || l.Close {
			t.Errorf("%q: %v %v", q, l, err)
		}
	}
	if l, _ := g.Numbered(ctx, Find{Q: "shereton"}, 1, 20); l.Meant != "sheraton" || l.Total != 1 {
		t.Errorf("the page must say what it looked for: %+v", l)
	}
	if l, _ := g.Numbered(ctx, Find{Q: "sheraton"}, 1, 20); l.Meant != "" {
		t.Error("nothing was put right here")
	}
	// Nothing has both words: the closest, and said to be so.
	if l, _ := g.Numbered(ctx, Find{Q: "sheraton kano"}, 1, 20); !l.Close || l.Total != 2 {
		t.Errorf("close ones: %+v", l)
	}
	for _, q := range []string{"zzzzqqqq", "xy", "0803 123", "bar", `"*) OR 1`} { // far from any word, or too short to guess
		if l, err := g.Numbered(ctx, Find{Q: q}, 1, 20); err != nil || l.Total != 0 {
			t.Errorf("%q found %+v %v", q, l, err)
		}
	}
	if l, _ := g.Numbered(ctx, Find{Q: "shereton", State: "Kano"}, 1, 20); l.Total != 0 {
		t.Error("a state still counts")
	}
}

func TestSuggestionsShowOnlyPublicHotels(t *testing.T) {
	g := shown(t, map[string]any{"name": "Palm Court", "state": "FCT", "city": "Garki"}, map[string]any{"name": "Palmsecret Lodge", "state": "Kano", "city": "Kano"})
	g.DB.Exec(`UPDATE hotels SET lifecycle='draft' WHERE id=2`)
	g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	s, err := g.Suggest(ctx, "pal", 5)
	if err != nil || len(s) != 1 || s[0].Name != "Palm Court" || s[0].Where != "Garki, Abuja" || s[0].Kind != "hotel" {
		t.Errorf("%v %v", s, err)
	}
	if s, _ := g.Suggest(ctx, "palmsecrat", 5); len(s) != 0 {
		t.Errorf("a draft was given away: %v", s)
	}
}

func TestSpellingIsQuickOnTheWholeDirectory(t *testing.T) {
	known := map[string]int{}
	for i := range 20000 {
		known[fmt.Sprintf("%c%c%c%cword%d", 'a'+i%26, 'a'+i/26%26, 'a'+i/676%26, 'a'+i%7, i%10)]++
	}
	known["sheraton"] = 3
	r := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			Right("shereton", known)
		}
	})
	if ms := r.NsPerOp() / 1e6; ms > 60 {
		t.Errorf("one word takes %d ms", ms)
	}
	if w, ok := Right("shereton", known); !ok || w != "sheraton" {
		t.Error(w)
	}
}

func TestReportsWaitForAPerson(t *testing.T) {
	g := shown(t, map[string]any{"name": "Palm Court", "state": "Lagos"}, map[string]any{"name": "Draft Inn", "state": "Kano"})
	g.DB.Exec(`UPDATE hotels SET lifecycle='draft' WHERE id=2`)
	if g.ReportHotel(ctx, 1, "nonsense", "") == nil || g.ReportHotel(ctx, 1, "other", " ") == nil || g.ReportHotel(ctx, 2, "closed", "") != ErrNotFound {
		t.Error("a report needs a reason and a public hotel")
	}
	for range 30 {
		if err := g.ReportHotel(ctx, 1, "closed", "It shut in May"); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.ReportHotel(ctx, 1, "photo", ""); err != nil {
		t.Fatal(err)
	}
	if n := count(t, g, `SELECT count(*) FROM reports`); n != 20 {
		t.Errorf("one hotel can fill the queue: %d", n)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='published'`) != 1 {
		t.Error("reports alone must not take a hotel down")
	}
	if g.AnswerReport(ctx, "rev", 1, true, false, "ok") == nil {
		t.Error("an answer needs words")
	}
	if err := g.AnswerReport(ctx, "rev", 1, false, true, "Called twice, the owner says it closed"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM reports WHERE status='open'`) != 0 || count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='archived'`) != 1 || count(t, g, `SELECT count(*) FROM audit WHERE action='report_fixed'`) != 1 {
		t.Error("one answer settles them all, hides the hotel and is written down")
	}
	if g.AnswerReport(ctx, "rev", 1, true, false, "again, the same") != ErrNotFound {
		t.Error("answered twice")
	}
	if l, err := g.Reports(ctx, false, 0); err != nil || len(l) != 20 {
		t.Errorf("answered: %d %v", len(l), err)
	}
}

func TestOnePictureIsNotTwoHotels(t *testing.T) {
	g := shown(t, map[string]any{"name": "First Inn", "state": "Lagos"}, map[string]any{"name": "Second Inn", "state": "Kano"})
	inbox(t, g, "same.jpg", photo(t, 640, 480))
	inbox(t, g, "i.json", []map[string]any{{"hotel_id": 1, "file": "same.jpg"}, {"hotel_id": 2, "file": "same.jpg"}})
	load(t, g, "images", "i.json", false)
	v, _ := g.Photos(ctx, PhotoAsk{})
	if p := v["photos"].([]Row); len(p) != 2 || fmt.Sprint(p[0]["shared"]) != "1" {
		t.Fatalf("%v", v)
	}
	if err := g.DecideImage(ctx, "rev", 1, true, "Letter from the owner, 1 Dec 2026"); err == nil {
		t.Error("the same picture was approved for a hotel while another has it")
	}
	if g.DecideImage(ctx, "rev", 2, false, "Not this hotel") != nil || g.DecideImage(ctx, "rev", 1, true, "Letter from the owner, 1 Dec 2026") != nil {
		t.Error("once it is only one hotel's, it can be approved")
	}
}
