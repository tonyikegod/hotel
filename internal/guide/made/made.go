// Package made builds a made-up hotel directory for tests: real towns, roads
// and parts of towns, and invented hotels. Nothing the server runs uses it.
package made

import (
	"database/sql"
	_ "embed"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
)

// Questions is the frozen question set (T210): questions.txt says how it is
// written and by whom.
//
//go:embed questions.txt
var Questions string

// Fresh is a second set, written after search was changed and scored once
// before anything in it was put right.
//
//go:embed fresh.txt
var Fresh string

// Third is a set of harder ones, written and saved before search was touched
// again (T233).
//
//go:embed third.txt
var Third string

// Fifth and Sixth were written on 2 January 2027 (T249), before and after
// search was put right.
//
//go:embed fifth.txt
var Fifth string

//go:embed sixth.txt
var Sixth string

// towns are real towns with real parts of town, so made-up hotels have
// the traps real addresses have: "Aba Road" in Port Harcourt, "Abuja" in an
// address in Suleja, towns called like their state, one name in two states.
var towns = []struct {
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

const shared = "Royal,Golden,Palm,Harmony,Grace,Peace,Crystal,Diamond,Emerald,Paradise,Sunrise,Victory,Unity,Comfort,Prestige,Premier,Imperial,Garden,Hillside,Riverside,Lagoon,Ocean,Star,Crown,Eagle,Lion,Heritage,Capital,Continental,Majestic,Blessed,Divine,Glory,Zion,Eden,Goshen,Jubilee,Ambassador,Senator,Presidential,Metro,Central,Classic,Elegant,Regal,Pearl,Sapphire,Ruby,Silver,Bluebell"
const streets = "Awolowo,Azikiwe,Ahmadu Bello,Tafawa Balewa,Unity,Market,Church,Hospital,Station,Independence,Adeniyi,Okafor,Bello,Obi,Ogunlana,Nnamdi,Murtala,Herbert Macaulay,Queens,Mission"

// Place is a known point, as guide.Place.
type Place struct {
	State, City string
	Lat, Lng    float64
}

// Fill puts n made-up hotels in real towns into a guide database. The same
// seed gives the same hotels. key is guide.Key.
func Fill(db *sql.DB, seed int64, n int, key func(string) string, places []Place) error {
	r := rand.New(rand.NewSource(seed))
	pick := func(list []string) string { return list[r.Intn(len(list))] }
	sharedNames, streetNames := strings.Split(shared, ","), strings.Split(streets, ",")
	var weighted []int
	for i, x := range towns {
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
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	add, err := tx.Prepare(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,amenities,source_hash,import_id,lifecycle,lat_e6,lng_e6,pin_precision,thin,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,'',?,1,?,'',0,?,?,?,?,?,'x','x')`)
	if err != nil {
		return err
	}
	has := []string{"WiFi", "Swimming Pool", "Parking Space", "Restaurant", "Bar", "Gym", "Air Conditioning", "Generator", "Conference Room"}
	for i := 1; i <= n; i++ {
		x := towns[pick2(r, weighted)]
		areas := strings.Split(x.areas, ",")
		var name string
		switch k := r.Intn(20); {
		case k < 3:
			name = pick(sharedNames) + " " + pick(kinds)
		case k < 6:
			name = pick(sharedNames) + " " + pick(sharedNames) + " " + pick(kinds)
		case k < 9:
			name = coin() + " " + pick(sharedNames) + " " + pick(kinds)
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
		address := fmt.Sprintf("%d %s %s, %s", 1+r.Intn(200), pick(streetNames), pick([]string{"Street", "Road", "Close", "Avenue", "Crescent"}), pick(areas))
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
			for _, p := range places {
				if p.State == x.state {
					lat, lng, exact = int64(p.Lat*1e6)+int64(r.Intn(90000)-45000), int64(p.Lng*1e6)+int64(r.Intn(90000)-45000), pick([]string{"building", "building", "street"})
				}
			}
		}
		if _, err := add.Exec(i, strconv.Itoa(i), name, key(name), x.state, x.town, address, "["+strings.Join(amen, ",")+"]", life, lat, lng, exact, r.Intn(16)); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`); err != nil {
		return err
	}
	return tx.Commit()
}

func pick2(r *rand.Rand, list []int) int { return list[r.Intn(len(list))] }

// Named are hotels whose names have words that also mean a date, a price, a
// place or a number of people. Search must not take such a name apart.
var Named = [][3]string{
	{"Weekend Suites", "Lagos", "Ikeja"}, {"Two Nights Inn", "Enugu", "Enugu"}, {"Friday Lodge", "Plateau", "Jos"}, {"Bar Beach Hotel", "Lagos", "Victoria Island"},
	{"Pool View Hotel", "Akwa Ibom", "Uyo"}, {"Lagos Palace Hotel", "FCT", "Garki"}, {"Tonight Guest House", "Delta", "Warri"}, {"Couple's Nest", "Delta", "Warri"},
	{"The Good Price Hotel", "Kaduna", "Kaduna"}, {"1960 Hotel", "Imo", "Owerri"}, {"20k Lodge", "Benue", "Makurdi"}, {"24 Hours Hotel", "Abia", "Aba"},
	{"Light House Hotel", "Cross River", "Calabar"}, {"Near East Hotel", "Kano", "Kano"}, {"My Place Hotel", "Oyo", "Ibadan"}, {"Best Hotel", "Kano", "Kano"},
	{"Delta Hotel", "Delta", "Asaba"}, {"Hotel de Jos", "Plateau", "Jos"}, {"New Year Hotel", "Edo", "Benin City"}, {"Two Rooms Apartments", "Lagos", "Lekki"},
	{"January Suites", "Kwara", "Ilorin"}, {"Family Hotel", "Ogun", "Abeokuta"}, {"Royal Tomorrow Hotel", "Rivers", "Port Harcourt"},
}

// FillNamed adds them after the n hotels of Fill.
func FillNamed(db *sql.DB, n int, key func(string) string) error {
	for i, h := range Named {
		if _, err := db.Exec(`INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,amenities,source_hash,import_id,lifecycle,thin,created_at,updated_at) VALUES(?,'t',?,?,?,?,?,'','1 Church Street, '||?,1,'[]','',0,'published',8,'x','x')`,
			n+i+1, strconv.Itoa(n+i+1), h[0], key(h[0]), h[1], h[2], h[2]); err != nil {
			return err
		}
	}
	_, err := db.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
	return err
}

// Fourth is from the kinds of search in the owner's brief of January 2027,
// written and saved before search was touched again (T243).
//
//go:embed fourth.txt
var Fourth string
