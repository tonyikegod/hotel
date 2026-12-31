package cloud

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// A hotel's answers reach guests with their month, what nobody answered is
// never a no, two owners can't overwrite each other, and an answer that goes
// against the amenities list isn't passed on (T194).
func TestHotelFacts(t *testing.T) {
	s := landingServer(t, 3)
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	s.cfg.Now = func() time.Time { return now }
	for _, h := range s.directory.list {
		if _, err := s.control.db.Exec(`INSERT INTO tenants(id,slug,name,mode,created_at) VALUES(?,?,?,'cloud','')`, h.ID, h.Slug, h.Name); err != nil {
			t.Fatal(err)
		}
	}
	page := func(path string) string {
		t.Helper()
		w := get(s, path)
		if w.Code != http.StatusOK {
			t.Fatal(path, w.Code)
		}
		return w.Body.String()
	}
	save := func(code, answer, note string, rev int64) error { return s.saveFact(ctx, 1, code, answer, note, rev) }
	if p := page("/h/inn001/"); strings.Contains(p, "Questions guests ask") {
		t.Error("nothing answered, nothing shown")
	}
	if p := page("/h/inn001/questions"); !strings.Contains(p, "Not known yet") || !strings.Contains(p, "noindex") || !strings.Contains(p, "Is there a lift?") {
		t.Error("what isn't known should be listed as such")
	}
	for _, x := range [][3]string{{"power", "yes", "Generator from 6pm"}, {"breakfast", "paid", "₦5,000 <b>each</b> card 4242424242424242"}, {"lift", "no", ""}} {
		if err := save(x[0], x[1], x[2], 0); err != nil {
			t.Fatal(x, err)
		}
	}
	for _, x := range []struct {
		code, answer string
		rev          int64
	}{{"power", "maybe", 1}, {"lift", "paid", 1}, {"helipad", "yes", 0}, {"power", "no", 0}, {"power", "no", 9}, {"power", "", 9}} {
		if save(x.code, x.answer, "", x.rev) == nil {
			t.Error("accepted", x)
		}
	}
	if save("power", "yes", strings.Repeat("a", factNote+1), 1) == nil {
		t.Error("a note without end")
	}
	for _, path := range []string{"/h/inn001/", "/h/inn001/questions"} {
		p := page(path)
		for _, want := range []string{"Is there light all day and all night?", "Generator from 6pm", "December 2026", "No, it costs extra", "&lt;b&gt;each", "[card number removed]"} {
			if !strings.Contains(p, want) {
				t.Errorf("%s should say %q", path, want)
			}
		}
		if strings.Contains(p, "<b>each") || strings.Contains(p, "4242") {
			t.Error(path, "shows what it was sent as it was sent")
		}
	}
	// Search engines are told what the page says, and no more.
	home := page("/h/inn001/")
	if !strings.Contains(home, `{"@type":"LocationFeatureSpecification","name":"Lift","value":false}`) || strings.Contains(home, "Swimming pool") {
		t.Error("the search engine data should match the page")
	}

	// Two people answer at once: one is told to look again.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, a := range []string{"yes", "no"} {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = s.saveFact(ctx, 1, "lift", a, "", 1) }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Error("exactly one should win:", errs)
	}

	// The list says pool, the answer says no: guests are told to ask.
	if _, err := s.control.db.Exec(`INSERT INTO public_pages(tenant_id,amenities,updated_at) VALUES(1,'Swimming pool','') ON CONFLICT(tenant_id) DO UPDATE SET amenities='Swimming pool'`); err != nil {
		t.Fatal(err)
	}
	if err := save("pool", "no", "", 0); err != nil {
		t.Fatal(err)
	}
	list, err := s.facts(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		if f.Code == "pool" && (!f.Clash || f.Known()) {
			t.Error("a clash was passed on")
		}
		if f.Code == "power" && f.Old {
			t.Error("answered today and called old")
		}
	}
	if p := page("/h/inn001/questions"); strings.Index(p, "Is there a swimming pool") < strings.Index(p, "Not known yet") {
		t.Error("a clash belongs with what isn't known")
	}

	// The hotel's own questions, up to a limit, and only its own.
	for i := range questionsMost + 1 {
		err := s.saveQuestion(ctx, 1, 0, fmt.Sprintf("Question %d?", i), "<script>x</script>", false)
		if (err == nil) != (i < questionsMost) {
			t.Fatal(i, err)
		}
	}
	if s.saveQuestion(ctx, 2, 1, "Mine?", "Yes", false) == nil || s.saveQuestion(ctx, 2, 1, "", "", true) == nil {
		t.Error("another hotel changed it")
	}
	if p := page("/h/inn001/questions"); !strings.Contains(p, "Question 3?") || strings.Contains(p, "<script>x") || strings.Contains(p, `content="noindex"`) {
		t.Error("the hotel's own questions")
	}

	// Side by side: whose word it is, and unknown isn't no.
	p := page("/compare?h=inn001&h=inn002")
	if got := cells(t, p, "Light day and night"); got != "✓ Yes Hotel’s answer, December 2026 | Not answered. Ask the hotel |" {
		t.Error(got)
	}
	if got := cells(t, p, "Breakfast included"); got != "No, it costs extra Hotel’s answer, December 2026 | Not answered. Ask the hotel |" {
		t.Error(got)
	}

	now = now.AddDate(0, 7, 0)
	list, _ = s.facts(ctx, 1)
	if !list[0].Old || !list[0].Known() || list[0].Month() != "December 2026" {
		t.Error("an old answer still shows, with its month, and the owner is asked to look again")
	}
}

func TestFactsInSearch(t *testing.T) {
	bits := func(names ...string) (n int) {
		for _, x := range names {
			n |= factBit(x)
		}
		return n
	}
	for _, x := range []struct {
		has   int
		pairs string
		want  int
	}{
		{0, "", 0},
		{bits("bar"), "pool yes,wifi paid,lift yes", bits("bar", "pool", "wifi")},
		{bits("pool", "wifi", "power"), "pool no,wifi no,power no", bits("wifi", "power")}, // no Wi-Fi in rooms isn't no Wi-Fi
		{bits("pool"), "gone yes", bits("pool")},
	} {
		if got := factBits(x.has, x.pairs); got != x.want {
			t.Errorf("%q over %b: %b, want %b", x.pairs, x.has, got, x.want)
		}
	}
	for _, a := range factAsks {
		if a.facility != "" && factBit(a.facility) == 0 {
			t.Error("no such facility:", a.facility)
		}
		if a.About != "" && !func() bool {
			for _, x := range reviewTopics {
				if x.Key == a.About {
					return true
				}
			}
			return false
		}() {
			t.Error("no such topic:", a.About)
		}
	}
}
