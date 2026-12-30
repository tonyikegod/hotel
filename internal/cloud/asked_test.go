package cloud

import (
	"context"
	"encoding/json"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hms/internal/guide"
)

// askServer lists directory hotels with the traps of T187, and joined ones.
func askServer(t *testing.T, joined ...listing) *Server {
	t.Helper()
	s, _ := guideServer(t)
	b, _ := json.Marshal([]map[string]any{
		{"hotel_id": 11, "name": "Aba Crystal Park Hotel", "state": "Abia", "city": "Aba", "address": "156 Port Harcourt Road"},
		{"hotel_id": 12, "name": "Blue Ribbon Suites", "state": "Rivers", "city": "Port Harcourt", "address": "304 Aba Road", "amenities": []string{"Swimming Pool"}},
		{"hotel_id": 13, "name": "Abats Lodge", "state": "Benue", "city": "Makurdi", "address": "Ankpa Quarters"},
		{"hotel_id": 14, "name": "Royal Hotel", "state": "Oyo", "city": "Ibadan", "address": "2 Bashorun Road"},
		{"hotel_id": 15, "name": "Royal Hotels", "state": "Kano", "city": "Kano", "address": "8 Zoo Road"},
	})
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "ask.json"), b, 0o644)
	s.guide.Queue(context.Background(), "hotels", "ask.json", false, "test")
	if _, err := s.guide.WorkOne(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE id!=3`)
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	s.directory.Lock()
	s.directory.list = joined
	s.directory.Unlock()
	return s
}

func results(s *Server, path string) string {
	b := html.UnescapeString(get(s, path).Body.String())
	_, b, _ = strings.Cut(b, `id="results"`)
	b, _, _ = strings.Cut(b, "<footer")
	return b
}

func TestFindPageSaysHowItWasRead(t *testing.T) {
	s := askServer(t)
	for _, c := range []struct {
		path string
		want []string
		not  []string
	}{
		{"/find?q=hotels+in+aba", []string{"Hotels in Aba, Abia", "Aba Crystal Park", "1 hotel"}, []string{"Abats", "Blue Ribbon", "Which one?"}},
		{"/find?q=hotels+with+pool+in+port+harcourt", []string{"Hotels in Port Harcourt, Rivers said to have a swimming pool", "Blue Ribbon"}, []string{"Aba Crystal"}},
		{"/find?q=royal+hotel", []string{"Which one?", `href="/find?q=royal+hotel&state=Kano"`, "Royal Hotels"}, nil},
		{"/directory?q=royal+hotel", []string{"Which one?", `href="/directory/Kano?q=royal+hotel"`}, nil},
		{"/find?q=lagos+kano+hotels", []string{"You named two places", `href="/find?state=Lagos"`}, []string{"Royal Hotels", "Check the spelling"}},
		{"/find?q=hotels+in+aba&state=Kano", []string{"Two different places", `href="/find?q=hotels+in+aba"`, `href="/find?state=Kano"`}, []string{"Royal Hotels", "Aba Crystal", "Check the spelling"}},
		{"/directory/Kano?q=hotels+in+aba", []string{"Two different places"}, []string{"Royal Hotels", "No hotels found"}},
		{"/find?q=crystal+park+kano", []string{"Nothing for “crystal park” in Kano State", "These are the closest", "Aba Crystal Park"}, nil},
		{"/find?q=hotels+near+me", []string{"tap “Use my location”"}, nil},
		{`/find?q=%3Cscript%3Ealert(1)%3C%2Fscript%3E+kano`, nil, []string{"<script>alert"}},
	} {
		got := results(s, c.path)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q", c.path, w)
			}
		}
		for _, w := range c.not {
			if strings.Contains(got, w) {
				t.Errorf("%s: has %q", c.path, w)
			}
		}
	}
}

// A search that could not be made isn't a search that found nothing.
func TestFindPageSaysWhenItCannotSearch(t *testing.T) {
	s := askServer(t)
	s.guide.DB.Exec(`ALTER TABLE hotels RENAME TO hotels_gone`)
	got := results(s, "/find?q=royal&has=pool")
	if !strings.Contains(got, "We couldn’t search just now") || strings.Contains(got, "Check the spelling") || strings.Contains(got, "No hotels match") {
		t.Error(got[:min(len(got), 600)])
	}
}

// Hotels that take bookings answer the same question, and a name typed comes
// before a featured hotel.
func TestJoinedHotelsAnswerTheSameQuestion(t *testing.T) {
	far := []window{{start: "2000", end: "2999"}}
	s := askServer(t,
		listing{ID: 1, Name: "Grand Aba Hotel", Slug: "grandaba", Area: "Ogbor Hill", City: "Aba", State: "Abia", has: guide.Bits([]string{"Swimming pool"})},
		listing{ID: 2, Name: "Bay Hotel", Slug: "bay", Area: "Kpirikpiri", City: "Abakaliki", State: "Ebonyi"},
		listing{ID: 3, Name: "Sunrise Inn", Slug: "sunrise", Area: "Palm Avenue", City: "Ikeja", State: "Lagos", windows: far},
		listing{ID: 4, Name: "Palm Inn", Slug: "palm", Area: "GRA", City: "Ikeja", State: "Lagos"},
		listing{ID: 5, Name: "Lagos Palace", Slug: "lagospalace", Area: "Garki", City: "Abuja", State: "FCT"})
	for q, want := range map[string]string{
		"hotels in aba": "grandaba", "aba": "grandaba", "hotels with a swimming pool in aba": "grandaba", "hotels with gym in aba": "", "abakaliki": "bay", "hotels in ebonyi": "bay",
		"palm": "palm sunrise", "palm inn ikeja": "palm sunrise", "hotels in ikeja": "sunrise palm", "hotels in lagos": "sunrise palm", "lagos palace": "lagospalace", "hotels in abuja": "lagospalace",
	} {
		list, err := s.matches(map[string][]string{"q": {q}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range list {
			got = append(got, h.Slug)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %v, want %s", q, got, want)
		}
	}
}

func TestSuggestionsPutAPlaceRight(t *testing.T) {
	s := askServer(t)
	for q, want := range map[string]string{"port+harcort": "Port Harcourt", "hotels+in+ikejja": "Ikeja", "royal": "Royal Hotel"} {
		if b := get(s, "/api/suggest?q="+q).Body.String(); !strings.Contains(b, `"name":"`+want) {
			t.Errorf("%s: %s", q, b)
		}
	}
}
