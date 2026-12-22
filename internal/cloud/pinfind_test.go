package cloud

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// T120: every way people copy a place out of Google Maps gives the pin.
func TestMapLinksAndNumbers(t *testing.T) {
	for in, want := range map[string][2]string{
		`6°27'35.4"N 7°32'16.8"E`: {"6.459833", "7.538000"},
		"https://www.google.com/maps/place/6%C2%B027'35.4%22N+7%C2%B032'16.8%22E/@6.4598,7.5355,17z/data=!3m1!4b1!4m4!3m3!8m2!3d6.459833!4d7.538": {"6.459833", "7.538"},
		"https://www.google.com/maps/place/Hotel+Excellence/@6.44,7.50,15z/data=!4m6!3m5!1s0x0:0x0!8m2!3d6.4512!4d7.5091":                         {"6.4512", "7.5091"},
		"https://maps.google.com/?q=6.4598,7.5380":       {"6.4598", "7.5380"},
		"https://www.google.com/maps/@6.4598,7.5380,18z": {"6.4598", "7.5380"},
		"6.4598, 7.5380":         {"6.4598", "7.5380"},
		"(6.459833 7.538)":       {"6.459833", "7.538"},
		`4°48'56.2"N 7°0'59.3"E`: {"4.815611", "7.016472"},
	} {
		a, b, ok := pairIn(in)
		if !ok || a != want[0] || b != want[1] {
			t.Errorf("%s: %s, %s (%v), want %v", in, a, b, ok, want)
		}
	}
	for _, in := range []string{"https://maps.app.goo.gl/abc123", "Nkpokiti Road, Enugu", "6, 7"} {
		if _, _, ok := pairIn(in); ok {
			t.Errorf("%q has no position", in)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShortMapLinksAreOpened(t *testing.T) {
	old := mapLinkClient
	t.Cleanup(func() { mapLinkClient = old })
	var asked []string
	mapLinkClient = &http.Client{CheckRedirect: old.CheckRedirect, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String())
		res := &http.Response{StatusCode: 302, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}
		switch r.URL.Host {
		case "maps.app.goo.gl":
			if r.URL.Path == "/evil" {
				res.Header.Set("Location", "https://evil.example/?q=1")
			} else {
				res.Header.Set("Location", "https://www.google.com/maps?ll=1&g_st=a")
			}
		case "www.google.com":
			res.Header.Set("Location", "https://www.google.com/maps/place/x/data=!3d6.45!4d7.53")
		}
		return res, nil
	})}
	long, err := longMapLink(context.Background(), "https://maps.app.goo.gl/AbC123")
	if err != nil || !strings.Contains(long, "!3d6.45!4d7.53") || len(asked) != 2 {
		t.Fatal(long, err, asked)
	}
	if _, err := longMapLink(context.Background(), "https://maps.app.goo.gl/evil"); err == nil {
		t.Fatal("a short link leading away from Google was followed")
	}
	asked = nil
	if l, err := longMapLink(context.Background(), "https://example.com/x"); err != nil || l != "https://example.com/x" || len(asked) != 0 {
		t.Fatal("only Google's short links are opened")
	}
}

func TestPinFromAddress(t *testing.T) {
	var got string
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		if !strings.Contains(r.Header.Get("User-Agent"), "ghms.ng") {
			w.WriteHeader(403)
			return
		}
		io.WriteString(w, `[
		 {"lat":"6.4589","lon":"7.5380","display_name":"Nkpokiti Road, Enugu","category":"highway","type":"residential","place_rank":26},
		 {"lat":"6.4590","lon":"7.5390","display_name":"Hotel Excellence, Nkpokiti Road","category":"tourism","type":"hotel","place_rank":30},
		 {"lat":"6.4413","lon":"7.4988","display_name":"Enugu","category":"place","type":"city","place_rank":16},
		 {"lat":"51.5","lon":"-0.1","display_name":"London","category":"place","type":"city","place_rank":16}]`)
	}))
	defer search.Close()
	t.Setenv("HMS_GEOCODER_URL", search.URL)
	geo = &geocoder{cache: map[string]geoAnswer{}}
	s := landingServer(t, 0)
	// No proved sign-up: no searches.
	if w := get(s, "/signup/place?q=Enugu"); w.Code != 400 {
		t.Fatal("anyone could use the search", w.Code)
	}
	id := "draft-1"
	data, _ := json.Marshal(draft{Name: "Hotel Excellence", Address: "12 Nkpokiti Road", Area: "Achara Layout", City: "Enugu", State: "Enugu"})
	if _, err := s.control.db.Exec(`INSERT INTO signups(id,phone,email,needs,purpose,code_hash,email_hash,code_expires_at,ip,created_at,updated_at,sends,step,data,verified_at) VALUES(?,'+2348030000000','','email','signup','','','x','127.0.0.1',?,?,1,'location',?,?)`, id, stamp(s.now()), stamp(s.now()), string(data), stamp(s.now())); err != nil {
		t.Fatal(err)
	}
	ask := func(q string) []placeHit {
		r := httptest.NewRequest("GET", "/signup/place?q="+q, nil)
		r.AddCookie(&http.Cookie{Name: "ah_signup", Value: id})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var out struct{ Places []placeHit }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return out.Places
	}
	hits := ask("12%20Nkpokiti%20Road%2C%20Achara%20Layout%2C%20Enugu%2C%20Enugu")
	if !strings.Contains(got, "countrycodes=ng") || !strings.Contains(got, "q=12+Nkpokiti+Road") {
		t.Fatal("asked", got)
	}
	if len(hits) != 3 || !hits[0].Pin || !hits[1].Pin || hits[2].Pin || hits[2].Label != "Enugu" {
		t.Fatalf("pins first, the town only to look at, London left out: %+v", hits)
	}
	if hits[0].What != "This street, not the building" || hits[1].What != "This place" {
		t.Fatalf("each says how exact it is: %+v", hits)
	}
	// A second search for the same words is answered from memory.
	got = ""
	ask("12%20Nkpokiti%20Road%2C%20Achara%20Layout%2C%20Enugu%2C%20Enugu")
	if got != "" {
		t.Fatal("asked the search again for the same words")
	}
	for range 40 {
		r := httptest.NewRequest("GET", "/signup/place?q=x", nil)
		r.AddCookie(&http.Cookie{Name: "ah_signup", Value: id})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code == 400 {
			return // limited
		}
	}
	t.Fatal("one sign-up can search without end")
}
