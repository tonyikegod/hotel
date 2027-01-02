// Package guide holds the hotel guide (T77): hotels in Nigeria that we know
// of but that have not signed up. Guests can find them; nobody can book them.
// It keeps its own database, so it has no way to reach bookings or payments.
package guide

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"hms/internal/store"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store is guide.db and the files beside it (<data>/guide/).
type Store struct {
	DB  *sql.DB
	Dir string
	Now func() time.Time
	// OfferAll, when set and true, offers every published hotel to search
	// engines, also those with only a name and town (T136).
	OfferAll func() bool

	trial bool                      // a throwaway copy (tryOut)
	tell  func(at, total int) error // where a trial run has come to

	wrote    atomic.Int64 // changes made by this program, so kept numbers are dropped at once
	lookMu   sync.Mutex
	lookAt   time.Time
	lookSaw  int64
	lookKept Row

	photoMu     sync.Mutex // the photo centre's numbers
	photoAt     time.Time
	photoSaw    int64
	photoKept   Row
	photoSlow   Row // numbers that read every photo
	photoSlowAt time.Time
	photoWork   bool // a job was running: a little old is fine

	countMu  sync.Mutex // public hotels by state, as of rev countRev
	countRev int64
	counts   map[string]int
	bestRev  int64
	bestDay  int

	find    atomic.Pointer[finder] // what search looks in (finder.go)
	finding atomic.Bool
	knownMu sync.Mutex // one search makes it, the others wait

	watch  watcher // kept.go
	keptMu sync.Mutex
	kept   map[string]*keptAnswer

	areaMu  sync.Mutex // where towns are on the map (areas.go)
	areaAt  map[string]areaSpot
	areaMap string

	discoveryOnce sync.Once // optional coordinate-free reviewed settlement hints
	discovery     discoveryIndex

	landMu sync.Mutex // the map's named places (ground.go)
	lands  *land

	factsMu  sync.Mutex
	factsRev int64
	facts    map[string]Facts
	best     []Card
}

// Problem is a mistake the person can fix; its text is shown to them.
type Problem string

func (p Problem) Error() string { return string(p) }

func problem(format string, a ...any) error { return Problem(fmt.Sprintf(format, a...)) }

// ErrNotFound means there is no such record.
var ErrNotFound = errors.New("not found")

// Open opens the guide in dir, creating it if needed.
func Open(dir string) (*Store, error) {
	for _, d := range []string{"", "inbox", "originals", "photos", "evidence"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o750); err != nil {
			return nil, err
		}
	}
	db, err := store.Open(filepath.Join(dir, "guide.db"))
	if err != nil {
		return nil, err
	}
	sub, _ := fs.Sub(migrations, "migrations")
	// The website and the import worker may both start with a new version and
	// meet here: the second one finds the work done when it looks again.
	if err := store.Migrate(db, sub); err != nil {
		time.Sleep(500 * time.Millisecond)
		if err := store.Migrate(db, sub); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{DB: db, Dir: dir, Now: time.Now}, nil
}

func (g *Store) Close() error {
	g.watch.close()
	return g.DB.Close()
}

func (g *Store) ts() string { return g.Now().UTC().Format(time.RFC3339) }

// tx runs fn in one transaction. public says the change could show to guests,
// which makes every kept page and list out of date at once.
func (g *Store) tx(ctx context.Context, public bool, fn func(*sql.Tx) error) error {
	tx, err := g.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	if public {
		if _, err := tx.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`); err != nil {
			return err
		}
	}
	g.wrote.Add(1)
	defer g.wrote.Add(1) // also after, for a look that began meanwhile
	return tx.Commit()
}

func (g *Store) log(tx *sql.Tx, who, action string, hotel int64, details string) error {
	_, err := tx.Exec(`INSERT INTO audit(who,action,hotel_id,details,created_at) VALUES(?,?,?,?,?)`, who, action, hotel, details, g.ts())
	return err
}

// Rev changes whenever something guests can see changes.
func (g *Store) Rev(ctx context.Context) (n int64) {
	g.DB.QueryRowContext(ctx, `SELECT v FROM meta WHERE k='rev'`).Scan(&n)
	return n
}

// States are the 36 states and the FCT, A to Z.
var States = []string{"Abia", "Adamawa", "Akwa Ibom", "Anambra", "Bauchi", "Bayelsa", "Benue", "Borno", "Cross River", "Delta", "Ebonyi", "Edo", "Ekiti", "Enugu", "FCT", "Gombe", "Imo", "Jigawa", "Kaduna", "Kano", "Katsina", "Kebbi", "Kogi", "Kwara", "Lagos", "Nasarawa", "Niger", "Ogun", "Ondo", "Osun", "Oyo", "Plateau", "Rivers", "Sokoto", "Taraba", "Yobe", "Zamfara"}

var stateNames = func() map[string]string {
	m := map[string]string{"abuja": "FCT", "fct": "FCT", "fctabuja": "FCT", "abujafct": "FCT", "federalcapitalterritory": "FCT", "nassarawa": "Nasarawa"}
	for _, s := range States {
		m[letters(s)] = s
	}
	return m
}()

func letters(s string) string {
	return strings.Map(func(r rune) rune {
		if r = unicode.ToLower(r); r >= 'a' && r <= 'z' {
			return r
		}
		return -1
	}, s)
}

// State puts a source's state name right: "Lagos12" is Lagos, "Abuja" and
// "Fct" are FCT. It gives "" for a name it doesn't know, never a guess.
func State(s string) string {
	k := letters(s)
	if n := stateNames[k]; n != "" {
		return n
	}
	return stateNames[strings.TrimSuffix(k, "state")]
}

var accents = strings.NewReplacer("à", "a", "á", "a", "â", "a", "ä", "a", "è", "e", "é", "e", "ê", "e", "ë", "e", "ẹ", "e", "ì", "i", "í", "i", "ò", "o", "ó", "o", "ô", "o", "ö", "o", "ọ", "o", "ṣ", "s", "ù", "u", "ú", "u", "ü", "u", "ç", "c", "&", " and ")

// Key is a name as compared, sorted and searched: small plain letters and
// digits with single spaces.
func Key(s string) string {
	s = accents.Replace(strings.ToLower(s))
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }), " ")
}

// loose is Key without the words most hotel names share, for spotting the
// same hotel written two ways. It only ever asks a person to look.
func loose(s string) string {
	out := []string{}
	for _, w := range strings.Fields(Key(s)) {
		switch w {
		case "hotel", "hotels", "and", "suites", "suite", "the", "ltd", "limited", "resort", "lodge", "guest", "house", "inn", "apartments", "apartment":
		default:
			out = append(out, w)
		}
	}
	return strings.Join(out, "")
}

var phoneShape = regexp.MustCompile(`^(?:\+?234|0)(\d{8,11})$`)

// Phone writes a Nigerian number as +234…, or gives "".
func Phone(s string) string {
	m := phoneShape.FindStringSubmatch(strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(s))
	if m == nil {
		return ""
	}
	n := strings.TrimPrefix(m[1], "0") // +234 0803…
	if Mobile("+234"+n) || len(n) >= 7 && len(n) <= 9 && n[0] >= '1' && n[0] <= '9' {
		return "+234" + n
	}
	return ""
}

// Mobile says whether a +234 number can get an SMS.
func Mobile(p string) bool {
	return len(p) == 14 && strings.HasPrefix(p, "+234") && (p[4] == '7' || p[4] == '8' || p[4] == '9')
}

// Masked shows only enough of a number to recognise it.
func Masked(p string) string {
	if len(p) < 8 {
		return ""
	}
	return "0" + p[4:7] + " ••• ••" + p[len(p)-2:]
}

// StreetAddress says whether an address names a place on the ground and not
// only a town or state.
func StreetAddress(address, city, state string) bool {
	k := Key(address)
	rest := " " + k + " "
	for _, w := range append(strings.Fields(Key(city+" "+state)), "nigeria", "state", "city", "town", "near", "area", "fct", "lga") {
		rest = strings.ReplaceAll(rest, " "+w+" ", " ")
	}
	rest = strings.TrimSpace(rest)
	return len(k) >= 10 && len(rest) >= 5 && len(strings.Fields(rest)) >= 2
}

// Km is the straight-line distance between two points.
func Km(a, b, c, d float64) float64 {
	const k = math.Pi / 180
	x, y := math.Sin((c-a)*k/2), math.Sin((d-b)*k/2)
	return 12742 * math.Asin(math.Sqrt(math.Min(1, x*x+math.Cos(a*k)*math.Cos(c*k)*y*y)))
}

// InNigeria is the country's outer box. It can't tell the border itself.
func InNigeria(lat, lng float64) bool { return lat >= 4.2 && lat <= 13.9 && lng >= 2.6 && lng <= 14.7 }

// Place is a town centre, for checking pins.
type Place struct {
	State, City string
	Lat, Lng    float64
}

// Places is set by the program (cloud keeps the list of towns).
var Places []Place

// CheckPin says what looks wrong with a point for a hotel in this state: ""
// when nothing does.
func CheckPin(state string, lat, lng float64) string {
	if math.IsNaN(lat) || math.IsNaN(lng) || lat == 0 && lng == 0 {
		return "no position"
	}
	near := func(a, b float64) float64 {
		best := math.Inf(1)
		for _, p := range Places {
			if p.State == state {
				best = math.Min(best, Km(a, b, p.Lat, p.Lng))
			}
		}
		return best
	}
	d := near(lat, lng)
	if swapped := near(lng, lat); (!InNigeria(lat, lng) || d > 100) && swapped < 60 {
		return "latitude and longitude look swapped"
	}
	if !InNigeria(lat, lng) {
		return "outside Nigeria"
	}
	for _, p := range Places {
		if Km(lat, lng, p.Lat, p.Lng) < .15 {
			return "this is the middle of " + p.City + ", not a hotel"
		}
	}
	if !math.IsInf(d, 1) && d > 300 {
		return "far from " + state
	}
	// In a big town of another state, and nowhere near one of its own.
	for _, p := range Places {
		if p.State != state && state != "" && d > 40 && !math.IsInf(d, 1) && Km(lat, lng, p.Lat, p.Lng) < 12 {
			return "this is in " + p.City + ", " + p.State + ", not in " + state
		}
	}
	return ""
}
