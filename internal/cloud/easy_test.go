package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"hms/internal/guide"
)

// TestEasyDiscovery is the pages a first-time guest meets (T224): places
// everybody knows on the home page, a spelling offered, distance from an
// airport only where a person checked the position, a map of the place, plain
// words, and always something to do next.
func TestEasyDiscovery(t *testing.T) {
	s := askServer(t)
	s.guide.DB.Exec(`UPDATE hotels SET lifecycle='archived'`) // only the ones below
	n := 0
	add := func(name, state, town, address, phone string) {
		n++
		if _, err := s.guide.DB.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,lifecycle,facilities,thin,phone,created_at,updated_at) VALUES(?,'e',?,?,?,?,?,?,1,'',0,'published',1,3,?,'x','x')`,
			7000+n, fmt.Sprint(n), name, guide.Key(name), state, town, address, phone); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 24; i++ {
		add(fmt.Sprintf("Number%d Hotel", i), "Lagos", "Ikeja", fmt.Sprintf("%d Allen Avenue", i+1), "")
		add(fmt.Sprintf("Hill%d Hotel", i), "Oyo", "Ibadan", fmt.Sprintf("%d Ring Road", i+1), "")
		add(fmt.Sprintf("Creek%d Hotel", i), "Rivers", "Port Harcourt", fmt.Sprintf("%d Aba Road", i+1), "")
	}
	for i, area := range []string{"Wuse 2", "Garki", "Jabi", "Gwarinpa"} { // spread out, as the real ones are
		add(fmt.Sprintf("Rock%d Hotel", i), "FCT", area, fmt.Sprintf("%d First Avenue", i+1), "")
	}
	add("Harmony Hotel", "Kogi", "Odo-Ere", "Ikaja, Odo-Ere", "")
	add("Runway Hotel", "Lagos", "Oshodi", "1 International Airport Road", "+2348030000009")
	add("Terminal Hotel", "Lagos", "Oshodi", "2 International Airport Road", "")
	runway, terminal := 7000+n-1, 7000+n
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	page := func(path string) string {
		t.Helper()
		w := get(s, path)
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	has := func(what, b string, want ...string) {
		t.Helper()
		for _, x := range want {
			if !strings.Contains(b, x) {
				t.Errorf("%s: lacks %q", what, x)
			}
		}
	}
	lacks := func(what, b string, no ...string) {
		t.Helper()
		for _, x := range no {
			if strings.Contains(b, x) {
				t.Errorf("%s: has %q", what, x)
			}
		}
	}

	home := page("/")
	has("home", home, `<b>Lagos</b><span>Lagos State · 26 hotels`, `<b>Abuja</b><span>Federal Capital Territory · 4 hotels`, `<b>Ibadan</b>`, `<b>Port Harcourt</b>`)
	if a, b := strings.Index(home, "<b>Lagos</b><span>Lagos State"), strings.Index(home, "<b>Abuja</b><span>Federal"); a > b || b > strings.Index(home, `<b>Ibadan</b>`) {
		t.Error("Lagos and Abuja come first")
	}

	find := func(q string) string { return page("/find?q=" + url.QueryEscape(q)) }
	b := find("Ikaja")
	has("Ikaja", b, `Did you mean <a href="/find?q=Ikeja">Ikeja, Lagos</a>? 24 hotels there.`, "Harmony Hotel", "No online booking yet")
	lacks("Ikaja", b, "Directory listing", `id="g-map"`)
	b = find("ikeja")
	lacks("ikeja", b, "Did you mean")
	has("ikeja", b, `id="g-map"`, `data-state="Lagos"`, "guide.js", "sbar trip-ready asked")
	lacks("ikeja", b, "The map shows every hotel here")
	has("with a facility", find("hotels with wifi in ikeja"), "The map shows every hotel here, not only the ones in your list.")
	b = page("/find?state=Lagos&check_in=2027-03-01&check_out=2027-03-03")
	has("a chosen state", b, `id="g-map"`)

	// the airport: said plainly when nothing is measured, then measured
	if err := s.guide.KeepPlaces(context.Background(), "1", []guide.MapPlace{{Name: "Murtala Muhammed International Airport", Kind: "aerodrome", Lat: 6.577, Lng: 3.321}}); err != nil {
		t.Fatal(err)
	}
	b = find("hotels near lagos airport")
	has("nothing measured", b, "We haven’t checked how far hotels are from Murtala Muhammed International Airport yet.", "Runway Hotel", "Terminal Hotel")
	lacks("nothing measured", b, "Closest to", " km</span>")
	s.guide.DB.Exec(`UPDATE hotels SET lat_e6=6560000,lng_e6=3330000,pin_precision='building' WHERE id=?`, terminal)
	s.guide.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	b = find("hotels near lagos airport")
	has("measured", b, "Closest to Murtala Muhammed International Airport", "<strong>1 hotel</strong> within 10 km, in a straight line", ">2.1 km</span>", "Others that match your words", "Call to book")
	if strings.Count(b, `data-title="Terminal Hotel"`) != 1 || strings.Index(b, "Terminal Hotel") > strings.Index(b, "Runway Hotel") {
		t.Error("the measured one comes first, once")
	}

	// always something to do next
	b = page(fmt.Sprintf("/directory/hotel/%d/terminal-hotel", terminal))
	has("no number", b, "Contact the hotel</a>", "https://www.google.com/maps/search/?api=1&amp;query=Terminal%20Hotel", "See other hotels", `href="#others"`, `id="others"`, "I know its phone number", "Get directions")
	b = page(fmt.Sprintf("/directory/hotel/%d/runway-hotel", runway))
	has("a number", b, "Call to book", "Call to ask for a room", "tel:&#43;2348030000009")
	lacks("a number", b, "Contact the hotel</a>", "I know its phone number")
	report := fmt.Sprintf("/directory/report/%d", terminal)
	if w := post(s, report, url.Values{"why": {"number"}, "note": {"ask me"}}); w.Code != 400 {
		t.Errorf("no number in it: %d", w.Code)
	}
	if w := post(s, report, url.Values{"why": {"number"}, "note": {"It is 0803 000 0010"}}); w.Code != 200 {
		t.Errorf("a number: %d %s", w.Code, w.Body)
	}
	list, err := s.guide.Reports(context.Background(), true, 0)
	if err != nil || len(list) != 1 || list[0]["why"] != "contact" || !strings.Contains(list[0]["note"].(string), "0803 000 0010") {
		t.Errorf("a number waits for a person, and only a number is taken: %v %v", list, err)
	}
	if b := page(fmt.Sprintf("/directory/hotel/%d/terminal-hotel", terminal)); strings.Contains(b, "0803 000 0010") {
		t.Error("nobody's word is public before a person checked it")
	}
}
