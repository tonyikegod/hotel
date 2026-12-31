package guide

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// realSearch is a small directory with the names and addresses that made
// ghms.ng answer wrongly on 30 December 2026, before T187.
func realSearch(t testing.TB) *Store {
	pool := []string{"Swimming Pool", "Bar"}
	return shown(t,
		map[string]any{"name": "Eko Hotel", "state": "Lagos", "city": "Victoria Island", "address": "1415 Adetokunbo Ademola Street, Victoria Island"},                                   // 1
		map[string]any{"name": "Eko Premier Hotel", "state": "Ogun", "city": "Abeokuta", "address": "Oju Iroko-Idiriko, Idiroko, Ipokia"},                                                // 2
		map[string]any{"name": "Carlcon Hotels Limited", "state": "Cross River", "city": "Calabar", "address": "Plot 57 Army Jetty Road, Ekorinim"},                                      // 3
		map[string]any{"name": "Abats Lodge", "state": "Benue", "city": "Makurdi", "address": "Behind Madugu Street Off Road, Ankpa Quarters G.R.A"},                                     // 4
		map[string]any{"name": "Aba Crystal Park Hotel", "state": "Abia", "city": "Aba", "address": "Crystal Park Avenue, 156 Port Harcourt Road"},                                       // 5
		map[string]any{"name": "Binez Hotels", "state": "Abia", "city": "Aba", "address": "5 / 11 Nwogu Street Umungasi", "amenities": pool},                                             // 6
		map[string]any{"name": "Blue Ribbon Suites Ltd", "state": "Rivers", "city": "Port Harcourt", "address": "304, Aba Road, Rumuokwurusi"},                                           // 7
		map[string]any{"name": "Bald Eagle Apartments", "state": "Ebonyi", "city": "Abakaliki", "address": "Plot 76A, Zone 17, Centenary City"},                                          // 8
		map[string]any{"name": "Hopelin Hotel Aba", "state": "Abia", "city": "Umuahia", "address": "90, Afaraukwu Road, Technical School, Mission Hill"},                                 // 9
		map[string]any{"name": "Bayview Resorts and Hotels Enugu", "state": "Enugu", "city": "Enugu", "address": "3 Ezillo Street, Independence Layout"},                                 // 10
		map[string]any{"name": "Dannic Hotels Enugu", "state": "Enugu", "city": "Enugu", "address": "3 Edem Close, New Haven", "amenities": pool},                                        // 11
		map[string]any{"name": "Dannic Hotels, Calabar", "state": "Cross River", "city": "Calabar", "address": "Ekorinim Industrial Estate Off M/M Highway"},                             // 12
		map[string]any{"name": "Abuja Royal Suites", "state": "FCT", "city": "Wuse 2", "address": "No. 3, Kudang Street, Off Monrovia Street, Wuse 2"},                                   // 13
		map[string]any{"name": "Adesuwa Royal Guest House", "state": "Lagos", "city": "Ketu", "address": "56 Yakubu Street, Off Jimoh Balogun"},                                          // 14
		map[string]any{"name": "Royal Hotel", "state": "Oyo", "city": "Ibadan", "address": "2 Bashorun Road"},                                                                            // 15
		map[string]any{"name": "Royal Hotels", "state": "Kano", "city": "Kano", "address": "8 Zoo Road"},                                                                                 // 16
		map[string]any{"name": "Zuma Rock Inn", "state": "Niger", "city": "Suleja", "address": "Km 3 Abuja Kaduna Road, Madalla"},                                                        // 17
		map[string]any{"name": "Mama's Place Lodge", "state": "Osun", "city": "Oshogbo", "address": "4 Oke Fia"},                                                                         // 18
		map[string]any{"name": "Palmcourt Suites", "state": "Lagos", "city": "Lekki", "address": "Admiralty Way, Lekki Phase One"},                                                       // 19
		map[string]any{"name": "Delta Hotel", "state": "Lagos", "city": "Yaba", "address": "5 Herbert Macaulay Way"},                                                                     // 20
		map[string]any{"name": "Asaba Grand", "state": "Delta", "city": "Asaba", "address": "Okpanam Road"},                                                                              // 21
		map[string]any{"name": "River Idah Hotel", "state": "Kogi", "city": "Idah", "address": "1 Ega Road"},                                                                             // 22
		map[string]any{"name": "Quiet Corner", "state": "Edo", "city": "Idah", "address": "7 Market Road"},                                                                               // 23
		map[string]any{"name": "Hôtel Ọlá", "state": "Oyo", "city": "Ibadan", "address": "9 Ring Road"},                                                                                  // 24
		map[string]any{"name": "With Love Apartments", "state": "Lagos", "city": "Lekki", "address": "2 Chevron Drive"},                                                                  // 25
		map[string]any{"name": "Pool View Resort", "state": "Lagos", "city": "Badagry", "address": "Marina, Badagry"},                                                                    // 26
		map[string]any{"name": "Lagos Palace", "state": "FCT", "city": "Garki", "address": "Area 11"},                                                                                    // 27
		map[string]any{"name": "Hotel Benin", "state": "Edo", "city": "Benin City", "address": "Ring Road"},                                                                              // 28
		map[string]any{"name": "Boli Royal Hotel", "state": "Edo", "city": "Benin", "address": "58 Idehen Street"},                                                                       // 29
		map[string]any{"name": "Hall Mark", "state": "Rivers", "city": "Port Harcourt", "address": "12 Trans Amadi", "amenities": []string{"Conference Hall", "Generator", "Free WiFi"}}, // 30
	)
}

func ids(l Listing) (out []int64) {
	for _, c := range l.Hotels {
		out = append(out, c.ID)
	}
	return out
}

func TestSearchFindsWhatWasMeant(t *testing.T) {
	g := realSearch(t)
	for _, c := range []struct {
		q, want, meant string // want: the hotels in order; "+" at the end: others may follow
	}{
		// names
		{"Eko Hotel", "1 2", ""}, {"eko hotel lagos", "1", ""}, {"EKO HOTEL, VICTORIA ISLAND", "1", ""}, {"eko premier", "2", ""}, {"Eko hotel vi", "1", ""},
		{"Royal Hotel", "15 16 +", ""}, {"royal hotel kano", "16", ""}, {"royal hotel in ibadan", "15", ""}, {"royal guest house", "14 +", ""},
		{"dannic", "11 12", ""}, {"dannic calabar", "12", ""}, {"Dannic Hotels Enugu", "11", ""},
		{"mamas place", "18", ""}, {"Mama's Place", "18", ""}, {"mama’s place osogbo", "18", ""}, {"mamas place oshogbo", "18", ""},
		{"palm court", "19", ""}, {"palmcourt lekki", "19", ""}, {"hotel ola", "24", ""}, {"ọla ibadan", "24", ""},
		{"with love", "25", ""}, {"with love apartments", "25", ""}, {"pool view", "26", ""}, {"lagos palace", "27", ""}, {"lagos palace abuja", "27", ""},
		{"delta hotel", "20 21", ""}, {"hopelin", "9", ""},
		// places
		{"hotels in Aba", "5 6", ""}, {"aba", "5 6", ""}, {"Aba hotels", "5 6", ""}, {"hotels in aba, abia", "5 6", ""}, {"best hotels in aba abia state", "5 6", ""},
		{"hotels in Abuja", "13 27", ""}, {"abuja hotels", "13 27", ""}, {"hotels in suleja", "17", ""}, {"fct", "13 27", ""}, {"hotels in wuse 2 abuja", "13", ""},
		{"hotels in benin", "28 29", ""}, {"hotels in lekki", "19 25", ""}, {"apartments in lekki", "25", ""}, {"hotels in lekki phase 1", "19", ""},
		{"port harcourt", "7 30", ""}, {"hotels in ph", "7 30", ""}, {"portharcourt hotel", "7 30", ""}, {"hotels in enugu", "10 11", ""},
		// facilities
		{"hotels with swimming pool in Enugu", "11", ""}, {"hotel with a pool and bar in aba", "6", ""}, {"swimming pool", "6 11", ""}, {"hotels with pool", "6 11", ""},
		{"hotels in port harcourt with wifi and constant light", "30", ""}, {"hotel in ph with gym", "", ""}, {"enugu hotels with a swimming pool", "11", ""},
		// slips
		{"hotels in port harcort", "7 30", "port harcourt"}, {"eko hotel lagoss", "1", "eko lagos"}, {"danic enugu", "11", "dannic enugu"}, {"bald eagel abakaliki", "8", "bald eagle abakaliki"},
		{"hopelim", "9", "hopelin"}, {"crystl park", "5", "crystal park"},
		// nothing
		{"zzqqxx", "", ""}, {"", "", ""}, {"hotel", "", ""}, {"   ", "", ""}, {"?!…", "", ""}, {"08031234567", "", ""},
	} {
		l, err := g.Numbered(ctx, Find{Q: c.q}, 1, 10)
		if err != nil {
			t.Fatalf("%q: %v", c.q, err)
		}
		if c.want == "" && len(Words(c.q)) == 0 { // nothing asked for: the whole list
			if l.Total != 30 {
				t.Errorf("%q: %d", c.q, l.Total)
			}
			continue
		}
		got := strings.Trim(fmt.Sprint(ids(l)), "[]")
		want, more := strings.CutSuffix(c.want, " +")
		if ok := got == want || more && strings.HasPrefix(got+" ", want+" "); !ok && !sameSet(got, want) || l.Close || l.Meant != c.meant {
			t.Errorf("%q: got %s, meant %q, close %v; want %s, meant %q\n   %+v", c.q, got, l.Meant, l.Close, c.want, c.meant, l.Plan)
		}
	}
}

// sameSet: a place's hotels may come in any order; a name's may not.
func sameSet(a, b string) bool {
	x, y := map[string]bool{}, map[string]bool{}
	for _, v := range strings.Fields(a) {
		x[v] = true
	}
	for _, v := range strings.Fields(b) {
		y[v] = true
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}

func TestSearchSaysWhatItCannotKnow(t *testing.T) {
	g := realSearch(t)
	ask := func(f Find) Listing {
		l, err := g.Numbered(ctx, f, 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	places := func(l Listing) string {
		var out []string
		for _, c := range l.Choices {
			out = append(out, c.State+":"+c.Town)
		}
		return strings.Join(out, " ")
	}
	// one name, two states: both are shown, and offered
	if l := ask(Find{Q: "hotels in Idah"}); !sameSet(strings.Trim(fmt.Sprint(ids(l)), "[]"), "22 23") || !sameSet(places(l), "Kogi:Idah Edo:Idah") || l.Plan.State != "" {
		t.Errorf("Idah: %v %s %+v", ids(l), places(l), l.Plan)
	}
	if l := ask(Find{Q: "hotels in Idah", State: "Edo"}); fmt.Sprint(ids(l)) != "[23]" || len(l.Choices) != 0 {
		t.Errorf("chosen: %v %s", ids(l), places(l))
	}
	if l := ask(Find{Q: "hotels in Idah Kogi"}); fmt.Sprint(ids(l)) != "[22]" || len(l.Choices) != 0 {
		t.Errorf("said: %v %s", ids(l), places(l))
	}
	if l := ask(Find{Q: "royal hotel"}); places(l) != "Kano: Oyo:" {
		t.Errorf("a shared name: %s", places(l))
	}
	// two places and nothing else
	if l := ask(Find{Q: "hotels in Lagos Kano"}); l.Plan.Clash == "" || places(l) != "Lagos: Kano:" {
		t.Errorf("two places: %+v %s", l.Plan, places(l))
	}
	// the filter is never overruled
	if l := ask(Find{Q: "hotels in Aba", State: "Kano"}); l.Clash != "aba" || l.Total != 0 {
		t.Errorf("filter: %q %d", l.Clash, l.Total)
	}
	if l := ask(Find{Q: "royal", State: "FCT"}); fmt.Sprint(ids(l)) != "[13]" {
		t.Errorf("filter with a name: %v", ids(l))
	}
	// not known is not "no": the count says how many don't say
	if l := ask(Find{Q: "hotels with pool in Aba"}); l.Total != 1 || l.Unsaid != 1 {
		t.Errorf("unsaid: %d %d", l.Total, l.Unsaid)
	}
	if l := ask(Find{Q: "hotels near me"}); !l.Plan.Near {
		t.Error("near me")
	}
	// a name that isn't there: the closest, and said to be so
	if l := ask(Find{Q: "eko hotel kano"}); !l.Close || len(l.Hotels) == 0 || l.Hotels[0].ID != 1 {
		t.Errorf("elsewhere: %v close %v", ids(l), l.Close)
	}
	// never a hotel in another state for a place that is known
	for _, q := range []string{"hotels in aba", "hotels in abuja", "hotels in suleja", "hotels in benin", "hotels in enugu"} {
		l := ask(Find{Q: q})
		for _, c := range l.Hotels {
			if c.State != l.Plan.State {
				t.Errorf("%q gave %s in %s", q, c.Name, c.State)
			}
		}
	}
}

// TestSearchPagesNeitherRepeatNorSkip walks every page of several questions.
func TestSearchPagesNeitherRepeatNorSkip(t *testing.T) {
	g := madeDirectory(t, 3, 1500)
	for _, q := range []string{"", "royal", "hotels in lagos", "hotels with parking in rivers", "golden palm kano nothing"} {
		seen, n := map[int64]bool{}, 0
		var total int
		for page := 1; ; page++ {
			l, err := g.Numbered(ctx, Find{Q: q}, page, 24)
			if err != nil {
				t.Fatal(err)
			}
			if total = l.Total; len(l.Hotels) == 0 {
				break
			}
			for _, c := range l.Hotels {
				if seen[c.ID] {
					t.Fatalf("%q: hotel %d twice", q, c.ID)
				}
				seen[c.ID] = true
				n++
			}
		}
		if n != total || n == 0 {
			t.Errorf("%q: %d of %d", q, n, total)
		}
	}
}

// TestOldIndexShowsNoHotelTakenDown: while a new index is being made, the last
// one still answers. A hotel taken down meanwhile must not come back.
func TestOldIndexShowsNoHotelTakenDown(t *testing.T) {
	g := realSearch(t)
	f, err := g.finder(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slow := *f
	slow.took, slow.made = time.Hour, time.Now() // as if it took so long that it isn't made again now
	g.find.Store(&slow)
	g.DB.Exec(`UPDATE hotels SET lifecycle='archived' WHERE id=1`)
	g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	l, err := g.Numbered(ctx, Find{Q: "eko"}, 1, 10)
	if err != nil || fmt.Sprint(ids(l)) != "[2]" {
		t.Errorf("%v %v", ids(l), err)
	}
	if s, _ := g.Suggest(ctx, "eko h", 5); len(s) != 1 || s[0].Name != "Eko Premier Hotel" {
		t.Errorf("suggested: %v", s)
	}
	slow.made = time.Now().Add(-24 * time.Hour) // its turn has come: made in the background
	g.find.Store(&slow)
	g.finder(ctx)
	for range 200 {
		if n := g.find.Load(); n.rev == g.Rev(ctx) {
			if len(n.list) != 29 {
				t.Errorf("%d hotels", len(n.list))
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("no new index was made")
}

// TestSearchKeepsAnsweringWhenTheDirectoryCannotBeRead: with an index the last
// one answers; without one it is an error, never "no hotels".
func TestSearchWithoutTheDirectory(t *testing.T) {
	g := realSearch(t)
	g.DB.Close()
	if l, err := g.Numbered(ctx, Find{Q: "eko"}, 1, 10); err == nil {
		t.Errorf("no error, %d hotels", l.Total)
	}
}

func TestSearchWhileTheDirectoryChanges(t *testing.T) {
	g := realSearch(t)
	var all sync.WaitGroup
	stop := make(chan struct{})
	for w := range 4 {
		all.Add(1)
		go func() {
			defer all.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				q := []string{"eko", "hotels in aba", "royl hotel", "dan"}[(i+w)%4]
				if l, err := g.Numbered(context.Background(), Find{Q: q}, 1, 10); err != nil || l.Total == 0 {
					t.Errorf("%q: %d %v", q, l.Total, err)
					return
				}
				g.Suggest(context.Background(), q, 5)
			}
		}()
	}
	for i := range 25 {
		g.DB.Exec(`UPDATE hotels SET address=? WHERE id=7`, fmt.Sprint(i, " Aba Road"))
		g.DB.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
		time.Sleep(4 * time.Millisecond)
	}
	close(stop)
	all.Wait()
}

func TestSuggestionsWhileTyping(t *testing.T) {
	g := realSearch(t)
	for q, want := range map[string]string{
		"eko": "Eko Hotel", "eko h": "Eko Hotel", "eko hotel la": "Eko Hotel", "roy": "Royal Hotel", "royal hotel i": "Royal Hotel", "danic": "Dannic Hotels, Calabar", "dannic cal": "Dannic Hotels, Calabar", "mamas": "Mama's Place Lodge", "palmc": "Palmcourt Suites",
	} {
		s, err := g.Suggest(ctx, q, 5)
		if err != nil || len(s) == 0 || s[0].Name != want {
			t.Errorf("%q: %v %v", q, s, err)
		}
	}
	for _, q := range []string{"aba", "suleja", "h", "hotel in", "in"} { // the place is offered, not hotels that only mention it
		s, _ := g.Suggest(ctx, q, 5)
		for _, x := range s {
			if !strings.Contains(strings.ToLower(x.Name), strings.Fields(q)[0]) {
				t.Errorf("%q: %v", q, x)
			}
		}
	}
}

func FuzzSearch(f *testing.F) {
	g := realSearch(f)
	for _, s := range []string{"eko hotel", `"*) OR 1`, "hotels with in with in", "near me near me", "in in in", "aba aba aba aba", "a\x00b\xff", "’’’ ''' ```", strings.Repeat("port harcourt ", 40), "g r a", "𝔢𝔨𝔬", "with", "with a", "lagos kano abuja"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		l, err := g.Numbered(ctx, Find{Q: q}, 1, 10)
		if err != nil {
			t.Fatal(err)
		}
		if l.Total < len(l.Hotels) || l.Total > 30 {
			t.Fatalf("%q: %d of %d", q, len(l.Hotels), l.Total)
		}
		again, _ := g.Numbered(ctx, Find{Q: q}, 1, 10)
		if fmt.Sprint(ids(l)) != fmt.Sprint(ids(again)) {
			t.Fatalf("%q: another order the second time", q)
		}
		for _, c := range l.Hotels {
			if l.Plan.State != "" && l.Plan.Sure && !l.Close && c.State != l.Plan.State && len(g.find.Load().named(strings.Join(plain(q), " "))) == 0 {
				t.Fatalf("%q read as %s gave %s", q, l.Plan.State, c.State)
			}
		}
		if _, err := g.Suggest(ctx, q, 5); err != nil {
			t.Fatal(err)
		}
	})
}

func TestCardBatchAcrossPages(t *testing.T) {
	g := realSearch(t)
	if _, err := g.DB.Exec("UPDATE hotels SET lifecycle='archived' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	spots := make([]Measured, 205)
	for i := range spots {
		spots[i] = Measured{ID: int64(3 - i%3), Km: float64(i)}
	}
	got, err := g.guestCards(ctx, spots, false)
	if err != nil {
		t.Fatal(err)
	}
	j := 0
	for _, s := range spots {
		if s.ID == 1 {
			continue
		}
		if j >= len(got) || got[j].ID != s.ID || got[j].Km != s.Km {
			t.Fatalf("lost order or distance at %d", j)
		}
		j++
	}
	if len(got) != j {
		t.Fatal("leaked archived card")
	}
	if cards, err := g.CardsAt(ctx, spots); err != nil || len(cards) != 0 {
		t.Fatal("missing pins", err, len(cards))
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if cards, err := g.guestCards(canceled, spots, false); err == nil || len(cards) != 0 {
		t.Fatal("ignored cancellation")
	}
}
