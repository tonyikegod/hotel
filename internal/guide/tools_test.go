package guide

import (
	"context"
	"strings"
	"testing"
)

// A hotel, as the tests of the tools need it.
func put(t *testing.T, g *Store, name, state, city, address string) int64 {
	t.Helper()
	res, err := g.DB.Exec(`INSERT INTO hotels(source,source_id,name,name_key,state,city,address,address_ok,source_hash,import_id,created_at,updated_at) VALUES('t',?,?,?,?,?,?,?,'',0,?,?)`,
		name+state+city, name, Key(name), state, city, address, address != "", g.ts(), g.ts())
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func places(t *testing.T) {
	old := Places
	Places = []Place{{State: "Lagos", City: "Ikeja", Lat: 6.6018, Lng: 3.3515}, {State: "Kano", City: "Kano", Lat: 12.0022, Lng: 8.5920}, {State: "Ogun", City: "Abeokuta", Lat: 7.1475, Lng: 3.3619}}
	t.Cleanup(func() { Places = old })
}

func TestQualityNumbersMatchTheirLists(t *testing.T) {
	g, ctx := open(t), context.Background()
	for i, city := range []string{"Ikeja", "Ikeja", "ikeja", "Ikejaa", "Lekki", ""} {
		put(t, g, "Hotel "+string(rune('A'+i)), "Lagos", city, map[bool]string{true: "1 Allen Avenue"}[i%2 == 0])
	}
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=6`)
	g.DB.Exec(`UPDATE hotels SET phone='+2348011111111',cover='x',lat_e6=1,lng_e6=1,lga='Ikeja',updated_at='2020-01-01T00:00:00Z' WHERE id=1`)
	q, err := g.Quality(ctx)
	if err != nil || q["total"] != int64(5) || q["good"] != int64(1) {
		t.Fatal(q, err)
	}
	lists := []string{"weak", "middling", "good", "old"}
	points := 0
	for _, p := range Parts {
		lists = append(lists, p[2])
		points += int(p[1][0]-'0')*map[bool]int{true: 10, false: 1}[len(p[1]) == 2] + map[bool]int{true: int(p[1][len(p[1])-1] - '0')}[len(p[1]) == 2]
	}
	if points != 100 {
		t.Error("the points must add up to 100:", points)
	}
	for _, l := range lists {
		r, err := g.Hotels(ctx, Work{Queue: l, Page: 1})
		if err != nil || int64(r["total"].(int)) != q[l] {
			t.Errorf("%s: %v in the score, %v in the list, %v", l, q[l], r["total"], err)
		}
	}
}

func TestTownsAndFixingMany(t *testing.T) {
	g, ctx := open(t), context.Background()
	var ids []int64
	for i, city := range []string{"Ikeja", "Ikeja", "ikeja", "Ikejaa", "Lekki", "Ajah"} {
		ids = append(ids, put(t, g, "Hotel "+string(rune('A'+i)), "Lagos", city, "1 Allen Avenue"))
	}
	kano := put(t, g, "Far Away", "Kano", "Ikejaa", "")
	list, err := g.TownNames(ctx, "Lagos")
	if err != nil {
		t.Fatal(err)
	}
	like := map[string]any{}
	for _, x := range list {
		like[x["town"].(string)] = x["like"]
	}
	if like["Ikeja"] != "" || like["ikeja"] != "Ikeja" || like["Ikejaa"] != "Ikeja" || like["Lekki"] != "" || like["Ajah"] != "" {
		t.Error(like)
	}
	if n, err := g.RenameTown(ctx, "a", "Lagos", "Ikejaa", " Ikeja "); n != 1 || err != nil {
		t.Error(n, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE city='Ikeja' AND fixed LIKE '%,city,%'`) != 1 || count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND city='Ikejaa'`, kano) != 1 {
		t.Error("only this state changes, and an import must leave it alone")
	}
	if _, err := g.RenameTown(ctx, "a", "Lagos", "Ikejaa", "Ikeja"); err == nil {
		t.Error("nothing was left to change")
	}
	if n, err := g.FixMany(ctx, "a", ids, "lga", "Ikeja"); n != 6 || err != nil {
		t.Error(n, err)
	}
	if n, err := g.FixMany(ctx, "a", ids[:2], "lga", "Eti-Osa"); n != 2 || err != nil || count(t, g, `SELECT count(*) FROM hotels WHERE fixed LIKE '%lga%lga%'`) != 0 {
		t.Error(n, err)
	}
	for _, bad := range []struct {
		ids       []int64
		what, val string
	}{{append(ids, kano), "lga", "Ikeja"}, {ids, "name", "X"}, {ids, "phone", "0801"}, {nil, "lga", "X"}, {ids, "lga", " "}} {
		if _, err := g.FixMany(ctx, "a", bad.ids, bad.what, bad.val); err == nil {
			t.Errorf("%v must be refused", bad)
		}
	}
}

func TestLandmarksAndPositionsFromTheMap(t *testing.T) {
	places(t)
	g, ctx := open(t), context.Background()
	a := put(t, g, "Palm Court Hotel", "Lagos", "Ikeja", "1 Allen Avenue")
	put(t, g, "Twin Towers Hotel", "Lagos", "Ikeja", "")
	put(t, g, "Twin Towers Suites", "Lagos", "Ikeja", "")
	put(t, g, "Desert Rose", "Kano", "Kano", "")
	put(t, g, "Wrong Side Hotel", "Lagos", "Ikeja", "")
	if _, err := g.PinsFromMap(ctx, "a"); err == nil {
		t.Error("there is no map yet")
	}
	list := []MapPlace{
		{"Palm Court", "hotel", 6.6050, 3.3500, nil}, {"Palm Court", "hotel", 6.6050, 3.3500, nil}, // twice: on the edge of two squares
		{"Twin Towers", "hotel", 6.6060, 3.3510, nil}, {"Desert Rose Hotel", "hotel", 12.01, 8.59, nil}, {"Desert Rose Guest House", "guest_house", 12.05, 8.50, nil},
		{"Wrong Side", "hotel", 12.00, 8.59, nil},
		{"Murtala Muhammed Airport", "aerodrome", 6.5774, 3.3212, nil}, {"Ikeja City Mall", "mall", 6.6140, 3.3578, nil}, {"LASUTH", "hospital", 6.5966, 3.3535, nil},
		{"A", "hospital", 6.6051, 3.3501, nil}, {"B", "hospital", 6.6052, 3.3501, nil}, {"Corner shop", "kiosk", 6.6050, 3.3500, nil}, {"Paris", "hotel", 48.8, 2.3, nil},
	}
	if err := g.KeepPlaces(ctx, "v1", list); err != nil {
		t.Fatal(err)
	}
	if v, n, _ := g.MapRead(ctx); v != "v1" || n != 10 {
		t.Error("a shop, a place abroad and a double must be left out:", v, n)
	}
	n, err := g.PinsFromMap(ctx, "a")
	if err != nil || n != 1 || count(t, g, `SELECT count(*) FROM pins WHERE hotel_id=? AND status='candidate' AND precision='unknown'`, a) != 1 {
		t.Fatal("only the one that is certain, and never approved:", n, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL`) != 0 {
		t.Error("the map must not set a position by itself")
	}
	if n, _ := g.PinsFromMap(ctx, "a"); n != 0 {
		t.Error("twice proposes nothing new:", n)
	}
	near, err := g.LandmarksNear(ctx, 6.6050, 3.3500)
	if err != nil || len(near) != 4 { // two hospitals at most, mall, airport
		t.Fatal(near, err)
	}
	if near[0].Name != "A" || near[0].Metres != 16 || near[0].Kind != "Hospital" || near[3].Name != "Murtala Muhammed Airport" || near[3].Metres < 4300 || near[3].Metres > 4500 {
		t.Error(near)
	}
	if (Landmark{Metres: 444}).Far() != "440 m" || (Landmark{Metres: 4412}).Far() != "4.4 km" {
		t.Error((Landmark{Metres: 444}).Far())
	}
}

// When the road beside a hotel on the map is the one in its address, two
// things agree: the proposal says so, and a person may approve it in a list.
func TestPositionsWhereTheStreetAgreesToo(t *testing.T) {
	places(t)
	g, ctx := open(t), context.Background()
	a := put(t, g, "Sunrise Hotel", "Lagos", "Ikeja", "12 Allen Ave., Ikeja")
	b := put(t, g, "Sunrise", "Lagos", "Ikeja", "4 Toyin St, Ikeja") // the same name, another road
	c := put(t, g, "Palm Court", "Lagos", "Ikeja", "9 Opebi Road")   // the name only
	put(t, g, "Moonlight Hotel", "Lagos", "Ikeja", "1 Allen Avenue") // two records, one place: which is it?
	put(t, g, "Moonlight", "Lagos", "Ikeja", "1b Allen Avenue")
	g.KeepPlaces(ctx, "v1", []MapPlace{
		{"Sunrise Hotel", "hotel", 6.6050, 3.3500, []string{"Allen Avenue", "Street"}}, {"Sunrise", "hotel", 6.5950, 3.3600, []string{"Toyin Street"}},
		{"Palm Court", "hotel", 6.6060, 3.3510, []string{"Kudirat Way"}}, {"Moonlight", "hotel", 6.6051, 3.3502, []string{"Allen Avenue"}}, {"Opebi", "neighbourhood", 6.59, 3.36, nil},
	})
	if n, err := g.PinsFromMap(ctx, "a"); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE street_ok=1 AND status='candidate'`) != 2 || count(t, g, `SELECT lat_e6 FROM pins WHERE hotel_id=?`, b) != 6595000 || count(t, g, `SELECT street_ok FROM pins WHERE hotel_id=?`, c) != 0 {
		t.Error("each Sunrise belongs on its own road")
	}
	if n, _ := g.PinsFromMap(ctx, "a"); n != 0 {
		t.Error("twice proposes nothing new:", n)
	}
	r, err := g.PinsReady(ctx, "Lagos", 1, 20)
	if err != nil || r["total"] != 2 || !strings.Contains(r["rows"].([]Row)[1]["evidence"].(string), "Allen Avenue") {
		t.Fatal(r, err)
	}
	id := func(hotel int64) int64 { return int64(count(t, g, `SELECT id FROM pins WHERE hotel_id=?`, hotel)) }
	if _, err := g.ApprovePins(ctx, "Ada", []PinChoice{{ID: id(c)}}); err == nil {
		t.Error("the name alone is not enough for the list")
	}
	if n, err := g.ApprovePins(ctx, "Ada", []PinChoice{{ID: id(a)}}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL`) != 1 || count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND lat_e6=6605000 AND pin_precision='street'`, a) != 1 || count(t, g, `SELECT count(*) FROM pins WHERE decided_by='Ada' AND status='approved'`) != 1 {
		t.Error("only what a person ticked, and no more exact than it is")
	}
	if _, err := g.ApprovePins(ctx, "Ada", []PinChoice{{ID: id(a)}}); err == nil {
		t.Error("approved already")
	}
	for _, x := range []struct {
		address, road string
		yes           bool
	}{
		{"12 Airport Rd, Effurun", "Airport Road", true}, {"KM 5 Benin-Sapele Rd.", "Benin Sapele Road", true}, {"3 Airport Road Extension", "Airport Road", true},
		{"12 Port Road", "Airport Road", false}, {"1 Main Road", "Main Road", false}, {"2 1st Avenue", "1st Avenue", false}, {"Ikeja", "Ikeja", false}, {"", "", false},
	} {
		if got := streetIn(x.address, []string{x.road}) != ""; got != x.yes {
			t.Errorf("%q on %q: %v", x.address, x.road, got)
		}
	}
}

func TestCheckProposesAndNeverDecides(t *testing.T) {
	places(t)
	g, ctx := open(t), context.Background()
	id := put(t, g, "Palm Court Hotel", "Lagos", "Ikeja", "12 Allen Avenue")
	g.AddContact(ctx, "a", id, "phone", "08031111111", "hotels.ng")
	g.DB.Exec(`INSERT INTO blocked_contacts VALUES('+2348099999999','agency','')`)
	arch := put(t, g, "Gone", "Lagos", "Ikeja", "")
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=?`, arch)
	if n, err := g.AskCheck(ctx, "a", []int64{id, arch}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if n, _ := g.AskCheck(ctx, "a", []int64{id}); n != 0 {
		t.Error("it is in line already")
	}
	if r, err := g.CheckNext(ctx, "2000", 0); r != nil || err != nil {
		t.Error("the day's number is used up", r, err)
	}
	r, err := g.CheckNext(ctx, "2000", 5)
	if err != nil || r["name"] != "Palm Court Hotel" {
		t.Fatal(r, err)
	}
	if err := g.CheckAgain(ctx, 0, "restart"); err != nil {
		t.Fatal(err)
	}
	if r, err = g.CheckNext(ctx, "2000", 5); err != nil || r == nil {
		t.Fatal("after a restart it goes on", err)
	}
	site := "https://palmcourt.example/contact"
	f := Found{Open: "open", Name: Fact{Value: "Palm Court Hotel Ikeja", URL: site}, Address: Fact{Value: "12, Allen Ave, Ikeja", URL: site + "/"}, Town: "Ikeja", State: "Lagos State",
		Phones:  []Fact{{Value: "0803 111 1111", URL: site}, {Value: "+234 803 111 1111", URL: "https://other.example/p"}, {Value: "08042222222", URL: site}, {Value: "08055555555", URL: "https://made-up.example"}, {Value: "08099999999", URL: site}, {Value: "12", URL: site}},
		Emails:  []Fact{{Value: "Info@PalmCourt.example", URL: site}},
		Website: Fact{Value: "palmcourt.example", URL: "javascript:alert(1)"},
		Spot:    &Spot{Lat: 12.0, Lng: 8.59, URL: site},
		Pages:   []WebPage{{"Palm Court", site}, {"Other", "https://www.other.example/p"}}}
	if err := g.KeepCheck(ctx, r["check"].(int64), id, f, 2, 35000); err != nil {
		t.Fatal(err)
	}
	l, err := g.Checks(ctx, "new", "Lagos", "palm", 0, 1, 10)
	if err != nil || l["total"] != 1 {
		t.Fatal(l, err)
	}
	x := l["rows"].([]Row)[0]
	if x["verdict"] != "agrees" || x["score"] != int64(100) || x["cost_micro"] != int64(35000) {
		t.Error(x["verdict"], x["score"], x["cost_micro"])
	}
	if count(t, g, `SELECT count(*) FROM contacts WHERE hotel_id=?`, id) != 3 || count(t, g, `SELECT count(*) FROM contacts WHERE status='approved' OR value LIKE '%55555%' OR value LIKE '%99999%'`) != 0 {
		t.Error("a claim without a page, a blocked number or an approval got in")
	}
	if count(t, g, `SELECT count(*) FROM pins`) != 0 {
		t.Error("a position in another state must be left out")
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=? AND phone='' AND email='' AND lat_e6 IS NULL AND address='12 Allen Avenue' AND lifecycle='draft'`, id) != 1 {
		t.Error("a check must not change the record")
	}
	if err := g.SeenCheck(ctx, "a", x["id"].(int64)); err != nil {
		t.Error(err)
	}
	if c, err := g.CheckCounts(ctx, "2000"); err != nil || c["new"] != int64(0) || c["agrees"] != int64(1) {
		t.Error(c, err)
	}
	// three tries, then it is given up
	g.AskCheck(ctx, "a", []int64{id})
	for i := 0; i < 3; i++ {
		r, _ = g.CheckNext(ctx, "2000", 99)
		g.CheckAgain(ctx, r["check"].(int64), "bad answer")
	}
	if r, _ = g.CheckNext(ctx, "2000", 99); r != nil || count(t, g, `SELECT count(*) FROM checks WHERE status='failed'`) != 1 {
		t.Error("it must be given up after three tries")
	}
}

func TestSameAddress(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{{"12 Allen Avenue", "12, Allen Ave., Ikeja, Lagos", true}, {"12 Allen Avenue", "45 Awolowo Road", false}, {"", "12 Allen", false}, {"Plot 5, Adeola Odeku Street, VI", "5 Adeola Odeku St, Victoria Island", true}} {
		if sameAddress(c.a, c.b) != c.same {
			t.Error(c)
		}
	}
}
