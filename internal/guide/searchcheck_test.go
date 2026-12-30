package guide

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"hms/internal/store"
)

// madeTowns are real towns with real parts of town, so made-up hotels have
// the traps real addresses have: "Aba Road" in Port Harcourt, "Abuja" in an
// address in Suleja, towns called like their state, one name in two states.
var madeTowns = []struct {
	state, town string
	n           int
	areas       string
}{
	{"Lagos", "Ikeja", 9, "Allen Avenue,Opebi,Oregun,GRA,Alausa"}, {"Lagos", "Lekki", 9, "Phase 1,Ikate,Chevron,Agungi"}, {"Lagos", "Victoria Island", 7, "Adeola Odeku,Oniru"}, {"Lagos", "Surulere", 5, "Aguda,Bode Thomas,Ojuelegba"},
	{"Lagos", "Ajah", 4, "Abraham Adesanya,Badore,Sangotedo"}, {"Lagos", "Ikorodu", 4, "Ebute,Agric,Igbogbo"}, {"Lagos", "Festac", 3, "Amuwo Odofin,Mile 2"}, {"Lagos", "Yaba", 3, "Sabo,Akoka"},
	{"FCT", "Garki", 6, "Area 11,Area 3,Garki 2"}, {"FCT", "Wuse", 6, "Wuse 2,Zone 5,Zone 4"}, {"FCT", "Maitama", 4, "Aguiyi Ironsi,Gana Street"}, {"FCT", "Gwarinpa", 5, "3rd Avenue,1st Avenue,Kado"}, {"FCT", "Lugbe", 3, "FHA,Trademore"}, {"FCT", "Kubwa", 3, "Phase 4,Byazhin"}, {"FCT", "Gwagwalada", 2, "Dagiri,Phase 3"},
	{"Niger", "Suleja", 3, "Abuja Kaduna Road,Madalla,Field Base"}, {"Niger", "Minna", 4, "Tunga,Bosso,Chanchaga"}, {"Niger", "Bida", 1, "Zungeru Road,Doko"},
	{"Rivers", "Port Harcourt", 11, "GRA Phase 2,Rumuokoro,Trans Amadi,Aba Road,Ada George,Eleme"}, {"Rivers", "Bonny", 1, "Finima,Coal Beach"}, {"Rivers", "Obio Akpor", 2, "Rumuola,Rumuigbo"},
	{"Abia", "Aba", 6, "Ogbor Hill,Faulks Road,Port Harcourt Road,Azikiwe Road"}, {"Abia", "Umuahia", 4, "Aba Road,Mission Hill,Afaraukwu"}, {"Abia", "Arochukwu", 1, "Ozu Abam,Barracks Road"},
	{"Akwa Ibom", "Uyo", 7, "Abak Road,Ewet Housing,Oron Road,Itam"}, {"Akwa Ibom", "Eket", 3, "Marina Road,Afaha Eket"}, {"Akwa Ibom", "Abak", 1, "Ikot Abasi Road,Hospital Road"}, {"Akwa Ibom", "Ikot Ekpene", 2, "Aba Road,Umuahia Road"},
	{"Cross River", "Calabar", 7, "Ekorinim,State Housing,Marian Road,Mary Slessor"}, {"Cross River", "Obudu", 1, "Ranch Road,Ikwomikwu"}, {"Cross River", "Ogoja", 1, "Igoli,Hospital Road"},
	{"Oyo", "Ibadan", 11, "Bodija,Ring Road,Challenge,Akobo,Bashorun,Mokola"}, {"Oyo", "Ogbomosho", 2, "Ilorin Road,Takie"}, {"Oyo", "Oyo", 1, "Owode,Akesan"},
	{"Osun", "Osogbo", 4, "Ogo Oluwa,Oke Fia"}, {"Osun", "Ile-Ife", 4, "Lagere,Parakin,Ibadan Road"}, {"Osun", "Ilesa", 2, "Isokun,Akure Road"},
	{"Ogun", "Abeokuta", 5, "Oke Mosan,Kuto,Lagos Road"}, {"Ogun", "Sagamu", 2, "GRA,Benin Expressway"}, {"Ogun", "Ota", 4, "Sango,Idiroko Road"}, {"Ogun", "Ijebu Ode", 3, "Ibadan Road,Igbeba"},
	{"Ondo", "Akure", 6, "Alagbaka,Oba Ile,Ijapo"}, {"Ondo", "Ondo", 2, "Yaba,Ife Road"}, {"Ondo", "Owo", 1, "Ikare Road,Benin Road"}, {"Ekiti", "Ado Ekiti", 4, "Iworoko Road,Ajilosun"}, {"Ekiti", "Ikere", 1, "Akure Road,Uro"},
	{"Edo", "Benin City", 10, "GRA,Sapele Road,Airport Road,Ugbowo,Ekenwan"}, {"Edo", "Auchi", 2, "Benin Okene Road,Jattu"}, {"Edo", "Ekpoma", 2, "Ujoelen,Royal Market Road"},
	{"Delta", "Warri", 7, "Effurun,Airport Road,Enerhen,Sapele Road"}, {"Delta", "Asaba", 6, "Okpanam Road,Summit Road,Cable Point"}, {"Delta", "Sapele", 2, "Warri Road,Amukpe"}, {"Delta", "Agbor", 2, "Old Lagos Asaba Road,Boji Boji"},
	{"Anambra", "Awka", 5, "Udoka Estate,Enugu Onitsha Expressway,Ifite"}, {"Anambra", "Onitsha", 5, "GRA,Awka Road,3-3"}, {"Anambra", "Nnewi", 3, "Umudim,Otolo"},
	{"Enugu", "Enugu", 9, "Independence Layout,New Haven,GRA,Trans Ekulu,Abakpa"}, {"Enugu", "Nsukka", 3, "Enugu Road,University Road"}, {"Ebonyi", "Abakaliki", 4, "Kpirikpiri,Enugu Abakaliki Expressway"},
	{"Imo", "Owerri", 8, "Ikenegbu,World Bank,Orlu Road,New Owerri"}, {"Imo", "Orlu", 2, "Owerri Road,Umuna"}, {"Imo", "Okigwe", 1, "Enugu Road,Umulolo"},
	{"Kaduna", "Kaduna", 7, "Barnawa,Ungwan Rimi,Kawo,Malali"}, {"Kaduna", "Zaria", 4, "Samaru,Sabon Gari,Kaduna Road"}, {"Kano", "Kano", 8, "Nassarawa GRA,Sabon Gari,Bompai,Zoo Road"},
	{"Plateau", "Jos", 6, "Rayfield,Bukuru,Zaria Road,Tudun Wada"}, {"Bauchi", "Bauchi", 3, "Jos Road,Fadaman Mada"}, {"Bauchi", "Azare", 1, "Kano Road,Jama are Road"}, {"Gombe", "Gombe", 3, "Tumfure,Biu Road"},
	{"Borno", "Maiduguri", 3, "Old GRA,Kano Road"}, {"Yobe", "Damaturu", 1, "Maiduguri Road,Gujba Road"}, {"Adamawa", "Yola", 3, "Jimeta,Numan Road"}, {"Adamawa", "Mubi", 1, "Yola Road,Kabang"}, {"Taraba", "Jalingo", 2, "Donga Road,Hammaruwa Way"},
	{"Benue", "Makurdi", 5, "High Level,Ankpa Quarters,Wurukum"}, {"Benue", "Gboko", 2, "Makurdi Road,Yandev"}, {"Benue", "Otukpo", 1, "Enugu Road,Ogiri Oko"}, {"Kogi", "Lokoja", 4, "Ganaja,Lokongoma,Okene Road"}, {"Kogi", "Okene", 1, "Lokoja Road,Auchi Road"}, {"Kogi", "Ankpa", 1, "Enugu Road,Angwa"},
	{"Kwara", "Ilorin", 6, "GRA,Tanke,Offa Road,Fate"}, {"Kwara", "Offa", 2, "Ilorin Road,Ajasse"}, {"Nasarawa", "Lafia", 3, "Jos Road,Bukan Sidi"}, {"Nasarawa", "Keffi", 2, "Abuja Road,High Court"}, {"Nasarawa", "Karu", 3, "Mararaba,Abuja Keffi Road,Nyanya"},
	{"Bayelsa", "Yenagoa", 5, "Amarata,Kpansia,Opolo"}, {"Sokoto", "Sokoto", 3, "Gusau Road,Mabera"}, {"Zamfara", "Gusau", 2, "Sokoto Road,Samaru"}, {"Kebbi", "Birnin Kebbi", 2, "Gwadangaji,Sokoto Road"}, {"Katsina", "Katsina", 3, "Kano Road,GRA"}, {"Jigawa", "Dutse", 1, "Kiyawa Road,Takur"},
	// one name, two states
	{"Kogi", "Idah", 1, "Ega,Ankpa Road"}, {"Edo", "Idah", 1, "Auchi Road,Market Road"}, {"Oyo", "Iseyin", 1, "Oyo Road,Koso"}, {"Osun", "Iwo", 1, "Ibadan Road,Oke Ola"}, {"Lagos", "Oke Ira", 1, "Ogba,Aguda"}, {"Ekiti", "Oke Ira", 1, "Market Road,Ado Road"},
}

const madeShared = "Royal,Golden,Palm,Harmony,Grace,Peace,Crystal,Diamond,Emerald,Paradise,Sunrise,Victory,Unity,Comfort,Prestige,Premier,Imperial,Garden,Hillside,Riverside,Lagoon,Ocean,Star,Crown,Eagle,Lion,Heritage,Capital,Continental,Majestic,Blessed,Divine,Glory,Zion,Eden,Goshen,Jubilee,Ambassador,Senator,Presidential,Metro,Central,Classic,Elegant,Regal,Pearl,Sapphire,Ruby,Silver,Bluebell"
const madeStreets = "Awolowo,Azikiwe,Ahmadu Bello,Tafawa Balewa,Unity,Market,Church,Hospital,Station,Independence,Adeniyi,Okafor,Bello,Obi,Ogunlana,Nnamdi,Murtala,Herbert Macaulay,Queens,Mission"

// madeDirectory fills a guide with n made-up hotels in real towns.
func madeDirectory(t testing.TB, seed int64, n int) *Store {
	t.Helper()
	g, r := open(t), rand.New(rand.NewSource(seed))
	pick := func(list []string) string { return list[r.Intn(len(list))] }
	shared, streets := strings.Split(madeShared, ","), strings.Split(madeStreets, ",")
	var weighted []int
	for i, x := range madeTowns {
		for range x.n {
			weighted = append(weighted, i)
		}
	}
	coin := func() string { // a family's or made-up name: "Degladys", "Oborevwori"
		s := ""
		for range 2 + r.Intn(3) {
			s += pick([]string{"a", "e", "i", "o", "u", "ba", "be", "chi", "da", "de", "ezi", "fe", "ga", "gbe", "ha", "ife", "ja", "ka", "ki", "ko", "la", "le", "li", "lo", "ma", "mi", "mo", "na", "ne", "nna", "nwa", "obi", "ola", "ore", "ra", "re", "ri", "sa", "se", "ta", "te", "to", "uche", "va", "wa", "ye", "yo", "za", "zi"})
		}
		s += pick([]string{"", "", "n", "s", "l", "x", "ns", "ph"})
		return strings.ToUpper(s[:1]) + s[1:]
	}
	kinds := []string{"Hotel", "Hotel", "Hotels", "Hotel and Suites", "Hotel & Suites", "Suites", "Guest House", "Lodge", "Inn", "Apartments", "Resort", "Hotels Ltd", "International Hotel", "Royal Suites", "Luxury Apartments", "Hotel Annex"}
	tx, err := g.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	add, err := tx.Prepare(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,amenities,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,thin,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,'',?,1,?,'',0,?,?,?,?,?,'x','x')`)
	if err != nil {
		t.Fatal(err)
	}
	has := []string{"WiFi", "Swimming Pool", "Parking Space", "Restaurant", "Bar", "Gym", "Air Conditioning", "Generator", "Conference Room"}
	for i := 1; i <= n; i++ {
		x := madeTowns[pick2(r, weighted)]
		areas := strings.Split(x.areas, ",")
		var name string
		switch k := r.Intn(20); {
		case k < 3:
			name = pick(shared) + " " + pick(kinds)
		case k < 6:
			name = pick(shared) + " " + pick(shared) + " " + pick(kinds)
		case k < 9:
			name = coin() + " " + pick(shared) + " " + pick(kinds)
		case k < 10:
			name = "The " + coin() + " " + pick(kinds)
		case k < 11:
			name = coin() + "'s " + pick(kinds)
		case k < 12:
			name = coin() + " " + pick(kinds) + ", " + x.town
		case k < 13:
			name = coin() + " " + coin() + " " + pick(kinds)
		case k < 14:
			name = pick([]string{"De", "Le", "La"}) + " " + coin() + " " + pick(kinds)
		default:
			name = coin() + " " + pick(kinds)
		}
		address := fmt.Sprintf("%d %s %s, %s", 1+r.Intn(200), pick(streets), pick([]string{"Street", "Road", "Close", "Avenue", "Crescent"}), pick(areas))
		if r.Intn(3) > 0 {
			address += ", " + x.town
		}
		var amen []string
		if r.Intn(4) > 0 {
			for _, a := range has {
				if r.Intn(3) == 0 {
					amen = append(amen, `"`+a+`"`)
				}
			}
		}
		life := "published"
		if i%25 == 0 {
			life = "draft"
		}
		var lat, lng any
		exact := ""
		if r.Intn(10) == 0 {
			for _, p := range Places {
				if p.State == x.state {
					lat, lng, exact = int64(p.Lat*1e6)+int64(r.Intn(90000)-45000), int64(p.Lng*1e6)+int64(r.Intn(90000)-45000), pick([]string{"building", "building", "street"})
				}
			}
		}
		if _, err := add.Exec(i, strconv.Itoa(i), name, Key(name), x.state, x.town, address, "["+strings.Join(amen, ",")+"]", life, lat, lng, exact, r.Intn(16)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := store.Count(context.Background(), g.DB); err != nil {
		t.Fatal(err)
	}
	return g
}

func pick2(r *rand.Rand, list []int) int { return list[r.Intn(len(list))] }

func TestAtLeast(t *testing.T) {
	for _, c := range []struct {
		right, n int
		want     float64
	}{{299, 299, .99003}, {298, 298, .98999}, {200, 200, .98513}, {995, 1000, .98952}, {0, 10, 0}, {1, 1, .05}} {
		if got := AtLeast(c.right, c.n); math.Abs(got-c.want) > 2e-5 {
			t.Errorf("%d of %d: %.5f, want %.5f", c.right, c.n, got, c.want)
		}
	}
}

func TestSearchQuestionsAreTheSameEveryTime(t *testing.T) {
	g := madeDirectory(t, 5, 1200)
	a, err := g.SearchQuestions(ctx, 9, 60, "dev")
	b, _ := g.SearchQuestions(ctx, 9, 60, "dev")
	h, _ := g.SearchQuestions(ctx, 9, 60, "holdout")
	if err != nil || len(a) == 0 || fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatal("not the same", err)
	}
	seen := map[int64]bool{}
	for _, q := range a {
		seen[q.Hotel] = true
	}
	for _, q := range h {
		if q.Hotel != 0 && seen[q.Hotel] {
			t.Fatalf("hotel %d is in both halves", q.Hotel)
		}
	}
	if p, err := ReadPeopleQuestions(strings.NewReader("Question,Hotel\nthat place by the bridge,12\n,\n")); err != nil || len(p) != 1 || p[0].Hotel != 12 {
		t.Error(p, err)
	}
	if _, err := ReadPeopleQuestions(strings.NewReader("a,b\n1,2")); err == nil {
		t.Error("columns must be named")
	}
}

// TestSearchReport prints the scores and the speed:
//
//	HMS_SEARCHCHECK=dev go test -run TestSearchReport -v ./internal/guide/
//	HMS_SEARCHCHECK=holdout HMS_SEARCHSIZES=8000,20000,50000,100000 …
func TestSearchReport(t *testing.T) {
	part := os.Getenv("HMS_SEARCHCHECK")
	if part == "" {
		t.Skip("set HMS_SEARCHCHECK=dev or holdout to measure")
	}
	seed := map[string]int64{"dev": 1, "holdout": 20261230}[part] // another directory too, with other made-up names
	g := madeDirectory(t, seed, 8000)
	qs, err := g.SearchQuestions(ctx, seed, 1500, part)
	if err != nil {
		t.Fatal(err)
	}
	list, err := g.ScoreSearch(ctx, qs, findAsks(g))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	WriteScores(&b, list, part == "dev")
	t.Logf("directory seed %d, %d questions, sha256 %x\n%s", seed, len(qs), sha256.Sum256([]byte(fmt.Sprintf("%+v", qs))), b.String())
	for _, s := range strings.Split(os.Getenv("HMS_SEARCHSIZES"), ",") {
		if n, _ := strconv.Atoi(s); n > 0 {
			searchSpeed(t, n)
		}
	}
}

var speedAsks = []struct{ name, q string }{
	{"exact name", ""}, {"one shared word", "royal hotel"}, {"two typos", "harmny hotell ibadn"}, {"place", "hotels in port harcourt"}, {"state", "lagos"},
	{"place and facility", "hotels with swimming pool in enugu"}, {"nothing like it", "zzqqxx wwvvkk"}, {"a long paste", strings.Repeat("golden palm royal harmony ", 8)}, {"odd signs", `"*) OR 1=1; -- %_ NEAR(`},
}

func searchSpeed(t *testing.T, n int) {
	g := madeDirectory(t, 7, n)
	ask := findAsks(g)
	var name string
	g.DB.QueryRow(`SELECT name||' '||city FROM hotels WHERE id=101`).Scan(&name)
	start := time.Now()
	ask(ctx, "warm up", 24)
	t.Logf("%d hotels, first search after a change: %s", n, time.Since(start).Round(time.Millisecond))
	for _, a := range speedAsks {
		if a.q == "" {
			a.q = name
		}
		var took []time.Duration
		for range 40 {
			at := time.Now()
			if _, err := ask(ctx, a.q, 24); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(at))
		}
		sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
		ms := func(i int) float64 { return float64(took[i].Microseconds()) / 1000 }
		t.Logf("  %-20s p50 %7.2f  p95 %7.2f  p99 %7.2f ms", a.name, ms(19), ms(37), ms(39))
	}
	for _, q := range []string{"go", "roy", "port h"} {
		at := time.Now()
		for range 40 {
			g.Suggest(ctx, q, 8)
		}
		t.Logf("  suggest %-12q mean %6.2f ms", q, float64(time.Since(at).Microseconds())/40000)
	}
}

// findAsks asks as the /find page does.
func findAsks(g *Store) Asker {
	return func(ctx context.Context, q string, size int) (Listing, error) {
		f := Find{Q: clip100(q)}
		if st := State(f.Q); st != "" {
			f.State, f.Q = st, ""
		}
		return g.Numbered(ctx, f, 1, size)
	}
}

func clip100(s string) string {
	if len(s) > 100 {
		return strings.ToValidUTF8(s[:100], "")
	}
	return s
}
