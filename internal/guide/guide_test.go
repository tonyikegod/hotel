package guide

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var ctx = context.Background()

func init() {
	Places = []Place{{"Lagos", "Ikeja", 6.59651, 3.34205}, {"Lagos", "Lagos", 6.45407, 3.39467}, {"FCT", "Abuja", 9.05785, 7.49508}, {"Kano", "Kano", 12.00012, 8.51672}}
}

func open(t testing.TB) *Store {
	t.Helper()
	g, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}

func inbox(t testing.TB, g *Store, name string, v any) {
	t.Helper()
	b, ok := v.([]byte)
	if !ok {
		b, _ = json.Marshal(v)
	}
	p := filepath.Join(g.Dir, "inbox", name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// load imports a file and gives new, changed, same, skipped.
func load(t testing.TB, g *Store, kind, name string, dry bool) ([4]int, []string) {
	t.Helper()
	id, err := g.Queue(ctx, kind, name, dry, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	var n [4]int
	var status string
	g.DB.QueryRow(`SELECT added,changed,same,skipped,status FROM imports WHERE id=?`, id).Scan(&n[0], &n[1], &n[2], &n[3], &status)
	if status != "done" {
		t.Fatalf("import is %s", status)
	}
	rows, _ := g.rows(ctx, `SELECT problem FROM import_problems WHERE import_id=?`, id)
	var out []string
	for _, r := range rows {
		out = append(out, r["problem"].(string))
	}
	return n, out
}

func has(list []string, part string) bool { return strings.Contains(strings.Join(list, "\n"), part) }

func count(t testing.TB, g *Store, q string, a ...any) (n int) {
	t.Helper()
	if err := g.DB.QueryRow(q, a...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

type m = map[string]any

func sample() []m {
	return []m{
		{"hotel_id": 1, "name": "Palm Court Hotel", "state": "Lagos12", "city": "Ikeja", "address": "12 Example Close, Ikeja", "latitude": 6.6012, "longitude": 3.3512, "phone": "0803 111 0001", "rooms": []m{{"name": "Deluxe", "rate": "25,000"}}, "amenities": []string{"Pool"}},
		{"hotel_id": 2, "name": "Palm Court", "state": "Lagos", "city": "Ikeja", "address": "Ikeja, Lagos"},
		{"hotel_id": 3, "name": "Hill View Inn", "state": "Fct", "city": "Wuse", "address": "4 Sample Street, Wuse", "latitude": 7.4951, "longitude": 9.0580},
		{"hotel_id": 4, "name": "Nowhere Lodge", "state": "Atlantis"},
		{"hotel_id": 5, "name": ""},
		{"name": "No ID Hotel", "state": "Lagos"},
	}
}

func TestStatesAndNames(t *testing.T) {
	if len(States) != 37 || !sort.StringsAreSorted(States) {
		t.Fatalf("want 36 states and FCT in order, have %d", len(States))
	}
	for in, want := range map[string]string{"Lagos12": "Lagos", "Abuja": "FCT", "Fct": "FCT", "FCT - Abuja": "FCT", "akwa-ibom state": "Akwa Ibom", "Nassarawa": "Nasarawa", "Niger State": "Niger", "Atlantis": "", "": ""} {
		if got := State(in); got != want {
			t.Errorf("State(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"0803 111 0001": "+2348031110001", "+234 803 111 0001": "+2348031110001", "+23408031110001": "+2348031110001", "01-234 5678": "+23412345678", "12345": "", "0600 000 0000": ""} {
		if got := Phone(in); got != want {
			t.Errorf("Phone(%q) = %q, want %q", in, got, want)
		}
	}
	if Mobile("+23412345678") || !Mobile("+2348031110001") || strings.Contains(Masked("+2348031110001"), "1110") {
		t.Error("mobile or masking is wrong")
	}
	for a, want := range map[string]bool{"12 Example Close, Ikeja": true, "Ikeja, Lagos": false, "Lagos State, Nigeria": false, "": false} {
		if StreetAddress(a, "Ikeja", "Lagos") != want {
			t.Errorf("StreetAddress(%q) should be %v", a, want)
		}
	}
	for _, c := range []struct {
		state    string
		lat, lng float64
		want     string
	}{{"Lagos", 6.6012, 3.3512, ""}, {"FCT", 7.4951, 9.0580, "swapped"}, {"Lagos", 6.59651, 3.34205, "middle of Ikeja"}, {"Lagos", 51.5, -0.1, "outside"}, {"Lagos", 12.01, 8.6, "far from"}, {"Lagos", 0, 0, "no position"}} {
		if got := CheckPin(c.state, c.lat, c.lng); (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("CheckPin(%s %v %v) = %q, want %q", c.state, c.lat, c.lng, got, c.want)
		}
	}
}

func TestImportIsSafeToRepeat(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", m{"schema": 7, "info": m{"x": []int{1}}, "hotels": sample()})
	if n, bad := load(t, g, "hotels", "h.json", true); n != [4]int{4, 0, 0, 2} || !has(bad, "unknown state") || count(t, g, `SELECT count(*) FROM hotels`) != 0 {
		t.Fatalf("a trial run must report and save nothing: %v %v", n, bad)
	}
	if n, _ := load(t, g, "hotels", "h.json", false); n != [4]int{4, 0, 0, 2} {
		t.Fatalf("first import %v", n)
	}
	if n, _ := load(t, g, "hotels", "h.json", false); n != [4]int{0, 0, 4, 2} {
		t.Fatalf("the same file again must change nothing: %v", n)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle!='draft' OR phone!='' OR lat_e6 IS NOT NULL`) != 0 {
		t.Fatal("imported hotels must start as drafts with nothing approved")
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE source_state='Lagos12' AND state='Lagos'`) != 1 || count(t, g, `SELECT count(*) FROM observed_rooms WHERE rate_kobo=2500000`) != 1 {
		t.Error("the source's own words or rates were lost")
	}
	if count(t, g, `SELECT count(*) FROM duplicates WHERE status='open'`) != 1 {
		t.Error("two like names in one state should be put to a person")
	}
	// Our own work stays when the source changes; untouched records follow it.
	if err := g.Edit(ctx, "a", 1, Edit{Name: "Palm Court Ikeja", State: "Lagos", City: "Ikeja", Address: "12 Example Close"}); err != nil {
		t.Fatal(err)
	}
	s := sample()
	s[0]["name"], s[2]["name"] = "Changed By Source", "Hill View Suites"
	inbox(t, g, "h2.json", s)
	n, bad := load(t, g, "hotels", "h2.json", false)
	if n != [4]int{0, 2, 2, 2} || !has(bad, "Ours was kept: name") {
		t.Errorf("second source version: %v %v", n, bad)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE name='Palm Court Ikeja' OR name='Hill View Suites'`) != 2 || count(t, g, `SELECT count(*) FROM raw_records WHERE hotel_id=1`) != 2 {
		t.Error("a checked hotel was overwritten, or a raw copy is missing")
	}
	if _, err := g.DB.Exec(`DELETE FROM audit`); err == nil {
		t.Error("the audit log must not be deletable")
	}
}

func TestInterruptedImportGoesOn(t *testing.T) {
	g := open(t)
	var list []m
	for i := 1; i <= 600; i++ {
		list = append(list, m{"hotel_id": i, "name": fmt.Sprintf("Test Hotel %d", i), "state": "Kano"})
	}
	inbox(t, g, "big.json", list)
	id, _ := g.Queue(ctx, "hotels", "big.json", false, "t")
	// As if the power went after the first batch.
	g.DB.Exec(`UPDATE imports SET status='running',beat_at='2000-01-01T00:00:00Z',position=250,added=250 WHERE id=?`, id)
	if did, err := g.WorkOne(ctx, ""); !did || err != nil {
		t.Fatal(did, err)
	}
	if n := count(t, g, `SELECT count(*) FROM hotels`); n != 350 || count(t, g, `SELECT added FROM imports WHERE id=?`, id) != 600 {
		t.Errorf("want the last 350 records, got %d", n)
	}
	id, _ = g.Queue(ctx, "hotels", "big.json", false, "t")
	g.DB.Exec(`UPDATE imports SET sha256='other',position=10 WHERE id=?`, id)
	if _, err := g.WorkOne(ctx, ""); err == nil {
		t.Error("a file that changed half-way must stop the import")
	}
	for _, name := range []string{"../guide.db", "/etc/passwd", ".hidden", "", "missing.json"} {
		if _, err := g.Queue(ctx, "hotels", name, false, "t"); err == nil {
			t.Errorf("file name %q must be refused", name)
		}
	}
	os.Symlink("/etc/passwd", filepath.Join(g.Dir, "inbox", "link.json"))
	if _, err := g.Queue(ctx, "hotels", "link.json", false, "t"); err == nil {
		t.Error("a link must be refused")
	}
}

func TestSQLiteExport(t *testing.T) {
	g, other := open(t), open(t)
	if _, err := other.DB.Exec(`CREATE TABLE v7_hotels(hotel_id INTEGER, hotel_name TEXT, state TEXT, amenities TEXT); INSERT INTO v7_hotels VALUES(9,'Box Inn','Kano','["Wifi"]'),(10,'Cube Inn','Kano',NULL)`); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(g.Dir, "inbox", "v7.sqlite")
	if _, err := other.DB.Exec(`VACUUM INTO ?`, p); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := g.Inspect(ctx, &out, p, "v7_hotels"); err != nil || !strings.Contains(out.String(), "hotel_name") || strings.Contains(out.String(), "Box") {
		t.Errorf("inspect must show fields and no data: %v\n%s", err, out.String())
	}
	id, _ := g.Queue(ctx, "hotels", "v7.sqlite", false, "t")
	if _, err := g.WorkOne(ctx, "v7_hotels"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT added FROM imports WHERE id=?`, id) != 2 || count(t, g, `SELECT count(*) FROM hotels WHERE amenities='["Wifi"]'`) != 1 {
		t.Error("the SQLite file was not read")
	}
	os.WriteFile(p+"-wal", []byte("x"), 0o644)
	if err := g.Inspect(ctx, &out, p, ""); err == nil {
		t.Error("a database still in use must be refused")
	}
}

// The layout our two collecting programs really write (seen 18 December 2026):
// V7 is hotels(id, state_slug, data) beside tables of its own, V8 is
// candidates(hotel_id, fingerprint, source_version, data). All data here is
// invented.
func TestCollectorFiles(t *testing.T) {
	g := open(t)
	save := func(name, sqlText string, data ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", filepath.Join(g.Dir, "inbox", name))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for i, d := range data {
			if i == 0 {
				if _, err := db.Exec(sqlText); err != nil {
					t.Fatal(err)
				}
			}
			q := `INSERT INTO hotels VALUES(?,'lagos',?)`
			if strings.Contains(sqlText, "candidates") {
				q = `INSERT INTO candidates VALUES(?,'f','7',?)`
			}
			if _, err := db.Exec(q, fmt.Sprint("HN", i, "S"), d); err != nil {
				t.Fatal(err)
			}
		}
	}
	const v7 = `CREATE TABLE crawl_gaps(url TEXT, state_slug TEXT); CREATE TABLE hotels(id TEXT PRIMARY KEY, state_slug TEXT, data TEXT); CREATE TABLE pages(url TEXT, next_url TEXT)`
	hotel := func(id, seen, road string) string {
		return `{"hotel_id":"` + id + `","name":"Sample Inn ` + id + `","state":"Lagos","city":"Ikeja","street_address":"` + road + `","latitude":6.6,"longitude":3.35,"amenities":["Wifi"],"property_type":"Hotel","direct_phone":"","direct_email":null,"listing_page":3,"observed_utc":"` + seen + `","source_url":"https://example.com/h/1","nightly_price_ngn":20000,"hotel_image_urls":["https://example.com/a.jpg"],"room_categories":[{"name":"Deluxe","offers":[]},{"name":"Standard","offers":[]}]}`
	}
	save("v7.sqlite", v7, hotel("HN0S", "2026-12-16T10:00:00Z", "4 Sample Road"), hotel("HN1S", "2026-12-16T10:00:00Z", "5 Sample Road"))
	if n, notes := load(t, g, "hotels", "v7.sqlite", false); n != [4]int{2, 0, 0, 0} || len(notes) != 0 {
		t.Fatalf("V7: %v %v", n, notes)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE source_id='HN0S' AND state='Lagos' AND city='Ikeja' AND address_ok=1 AND room_names='Deluxe · Standard' AND amenities='["Wifi"]' AND lifecycle='draft'`) != 1 || count(t, g, `SELECT count(*) FROM pins WHERE status='candidate'`) != 2 {
		t.Error("V7's details were not read")
	}
	if count(t, g, `SELECT count(*) FROM images`) != 0 {
		t.Error("links to another site's photos are not photos we may show")
	}
	// Collected again later: only the hotel that really changed counts.
	save("v7b.sqlite", v7, hotel("HN0S", "2026-12-18T10:00:00Z", "4 Sample Road"), hotel("HN1S", "2026-12-18T10:00:00Z", "9 Sample Road"))
	if n, _ := load(t, g, "hotels", "v7b.sqlite", false); n != [4]int{0, 1, 1, 0} {
		t.Errorf("V7 again: %v", n)
	}

	const v8 = `CREATE TABLE candidates(hotel_id TEXT PRIMARY KEY, fingerprint TEXT, source_version TEXT, data TEXT)`
	save("v8.sqlite", v8,
		`{"hotel_id":"HN0S","name":"Sample Inn","full_address":"4 Sample Road","ownership_verified":false,"status":"candidate","sources":["https://example.com"],"candidate_phones":[{"value":"0803 111 0001","source":"hotel website","source_url":"https://example.com/contact","confidence":"high"},"08031110002"],"candidate_emails":[{"email":"desk@example.com"}],"candidate_whatsapp":["08031110003"]}`,
		`{"hotel_id":"HN1S","name":"Sample Inn 1","status":"none","sources":[],"candidate_phones":[],"candidate_emails":[],"candidate_whatsapp":[]}`)
	if n, notes := load(t, g, "contacts", "v8.sqlite", false); n != [4]int{1, 0, 0, 1} || len(notes) != 0 {
		t.Fatalf("V8: %v %v", n, notes)
	}
	for q, want := range map[string]int{
		`SELECT count(*) FROM contacts WHERE status='candidate'`:                                                                             4,
		`SELECT count(*) FROM contacts WHERE value='+2348031110001' AND source='hotel website' AND source_url='https://example.com/contact'`: 1,
		`SELECT count(*) FROM contacts WHERE value='+2348031110002' AND source='contact file'`:                                               1,
		`SELECT count(*) FROM contacts WHERE value='desk@example.com' AND kind='email'`:                                                      1,
		`SELECT count(*) FROM contacts WHERE value='+2348031110003' AND source LIKE '%WhatsApp'`:                                             1,
		`SELECT count(*) FROM hotels WHERE phone!=''`:                                                                                        0, // nothing is public until a person approves it
	} {
		if n := count(t, g, q); n != want {
			t.Errorf("%d, want %d: %s", n, want, q)
		}
	}
}

func TestContactFileWithPositions(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []any{map[string]any{"hotel_id": 1, "name": "Pin Inn", "state": "Lagos", "city": "Ikeja", "property_type": "Free wi-fi"}, map[string]any{"hotel_id": 2, "name": "Far Inn", "state": "Kano", "property_type": "Guest house"}})
	load(t, g, "hotels", "h.json", false)
	inbox(t, g, "osm.json", []any{
		map[string]any{"hotel_id": 1, "source": "OpenStreetMap", "source_url": "https://www.openstreetmap.org/node/1", "latitude": 6.6, "longitude": 3.35, "phones": []string{"+234 803 111 0001"}},
		map[string]any{"hotel_id": 2, "source": "OpenStreetMap", "latitude": 6.6, "longitude": 3.35}})
	if n, notes := load(t, g, "contacts", "osm.json", false); n != [4]int{2, 0, 0, 0} || len(notes) != 0 {
		t.Fatalf("%v %v", n, notes)
	}
	if n, _ := load(t, g, "contacts", "osm.json", false); n != [4]int{0, 0, 2, 0} {
		t.Errorf("the same file again: %v", n)
	}
	if count(t, g, `SELECT count(*) FROM pins WHERE status='candidate' AND source='OpenStreetMap'`) != 2 || count(t, g, `SELECT count(*) FROM pins WHERE warning!=''`) != 1 {
		t.Error("positions wait for a person, and one far from its state is marked")
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE property_type=''`) != 1 {
		t.Error("\"Free wi-fi\" isn't a kind of hotel")
	}
}

func TestMissingAndEmptyFilesSaySo(t *testing.T) {
	g := open(t)
	p := filepath.Join(g.Dir, "inbox", "gone.sqlite")
	if err := g.Inspect(ctx, &bytes.Buffer{}, p, ""); err == nil || !strings.Contains(err.Error(), "there is no file") {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("looking at a missing file must not make one")
	}
	os.WriteFile(p, nil, 0o644)
	g.Queue(ctx, "hotels", "gone.sqlite", true, "t")
	if _, err := g.WorkOne(ctx, ""); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Errorf("an empty file: %v", err)
	}
}

func photo(t testing.TB, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	img.Set(1, 1, color.White)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestContactsAndPhotosFollowTheID(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", sample())
	load(t, g, "hotels", "h.json", false)
	inbox(t, g, "c.json", []m{
		{"hotel_id": "hotels.ng:2", "contacts": []m{{"value": "0803 222 0002", "source": "osm"}, {"value": "info@palm.example", "source": "osm"}}},
		{"hotel_id": 3, "phone": "0803 222 0002", "source": "osm"},
		{"hotel_id": 3, "phone": "call us"},
		{"hotel_id": 99, "phone": "0803 222 0009"},
	})
	if _, bad := load(t, g, "contacts", "c.json", false); !has(bad, "no hotel with this ID") || !has(bad, "can't be read") {
		t.Errorf("problems: %v", bad)
	}
	if count(t, g, `SELECT count(*) FROM contacts WHERE hotel_id=2`) != 2 || count(t, g, `SELECT count(*) FROM hotels WHERE phone!='' OR email!=''`) != 0 {
		t.Error("contacts must be joined by ID and stay private")
	}

	pic := photo(t, 640, 480)
	sum := sha256.Sum256(pic)
	inbox(t, g, "img/a.jpg", pic)
	inbox(t, g, "img/bad.jpg", []byte("<html>not a photo</html>"))
	inbox(t, g, "img/small.jpg", photo(t, 60, 40))
	outside := filepath.Join(t.TempDir(), "secret.jpg")
	os.WriteFile(outside, pic, 0o644)
	os.Symlink(outside, filepath.Join(g.Dir, "inbox", "img", "link.jpg"))
	inbox(t, g, "i.json", []m{
		{"hotel_id": 1, "file": "img/a.jpg", "sha256": hex.EncodeToString(sum[:]), "room": "Deluxe"},
		{"hotel_id": 1, "file": "img/a.jpg"},
		{"hotel_id": 2, "file": "img/a.jpg", "sha256": strings.Repeat("0", 64)},
		{"hotel_id": 2, "file": "../../guide.db"},
		{"hotel_id": 2, "file": "img/link.jpg"},
		{"hotel_id": 2, "file": "img/bad.jpg"},
		{"hotel_id": 2, "file": "img/small.jpg"},
		{"hotel_id": 2, "file": "https://example.com/a.jpg"},
	})
	n, bad := load(t, g, "images", "i.json", false)
	if n != [4]int{1, 0, 1, 6} {
		t.Errorf("photos: %v %v", n, bad)
	}
	for _, want := range []string{"checksum", "outside the inbox", "a kind we can't use", "too small", "only a web link"} {
		if !has(bad, want) {
			t.Errorf("no problem about %q in %v", want, bad)
		}
	}
	hash := hex.EncodeToString(sum[:])
	if count(t, g, `SELECT count(*) FROM images WHERE hotel_id=1 AND room='Deluxe' AND status='staged'`) != 1 || g.PhotoShown(ctx, hash) {
		t.Error("the photo must wait for approval with its room")
	}
	g.SetLifecycle(ctx, "a", []int64{1}, "published", "Owner confirmed, 17 Dec 2026")
	if err := decide(g, true, 1); err == nil {
		t.Error("a photo needs a permission note")
	}
	permit(t, g, 1)
	if err := decide(g, true, 1); err == nil {
		t.Error("while its hotel may be a double, a photo can't be approved")
	}
	g.DecideDuplicate(ctx, "a", 1, false, 0)
	if err := decide(g, true, 1); err != nil {
		t.Fatal(err)
	}
	if g.PhotoShown(ctx, hash) {
		t.Error("the photo of a hotel that isn't public must stay private")
	}
	if n, _ := g.SetLifecycle(ctx, "a", []int64{1}, "published", "Owner confirmed, 17 Dec 2026"); n.Changed != 1 || !g.PhotoShown(ctx, hash) {
		t.Error("the approved photo should show now")
	}
}

func TestReviewRules(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", sample())
	load(t, g, "hotels", "h.json", false)
	if n, _ := g.SetLifecycle(ctx, "a", []int64{1, 2, 3, 4}, "published", "Owner confirmed, 17 Dec 2026"); n.Changed != 1 || len(n.Refused) != 3 {
		t.Errorf("%+v; only hotel 3 has a state and no open double", n)
	}
	if err := g.DecideDuplicate(ctx, "a", 1, true, 1); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE id=2 AND lifecycle='archived'`) != 1 {
		t.Error("the double should be archived, not deleted")
	}
	// Contacts.
	if err := g.DecideContact(ctx, "a", 1, true, "", ""); err == nil {
		t.Error("approval needs a note")
	}
	g.AddContact(ctx, "a", 3, "phone", "0803 111 0001", "poster")
	if err := g.DecideContact(ctx, "a", 1, true, "Called, manager answered", ""); err == nil || !strings.Contains(err.Error(), "other hotels") {
		t.Errorf("a shared number needs written permission: %v", err)
	}
	if err := g.DecideContact(ctx, "a", 1, true, "Called, manager answered", "Group office letter for hotel 1"); err != nil {
		t.Fatal(err)
	}
	if err := g.BlockContact(ctx, "a", "08031110001", "Booking agency"); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE phone!=''`) != 0 || g.DecideContact(ctx, "a", 1, true, "Called, manager answered", "Group office letter") == nil {
		t.Error("a blocked number must go everywhere and stay away")
	}
	// Pins. Hotel 3's came with latitude and longitude swapped.
	if err := g.DecidePin(ctx, "a", 2, true, "building", "Satellite picture checked"); err == nil || !strings.Contains(err.Error(), "swapped") {
		t.Errorf("a swapped pin: %v", err)
	}
	if err := g.DecidePin(ctx, "a", 1, true, "area", "Satellite picture checked"); err == nil {
		t.Error("an area is not exact enough")
	}
	if err := g.DecidePin(ctx, "a", 1, true, "building", "Satellite picture checked"); err != nil {
		t.Fatal(err)
	}
	if err := g.Edit(ctx, "a", 1, Edit{Name: "Palm Court", State: "Lagos", City: "Ikeja", Address: "Ikeja"}); err != nil {
		t.Fatal(err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL`) != 0 {
		t.Error("without a street address the hotel must leave the map")
	}
	if err := g.DecidePin(ctx, "a", 1, true, "building", "Satellite picture checked"); err == nil {
		t.Error("a pin needs a street address")
	}
}

// claimable is one published hotel with an approved mobile number.
func claimable(t testing.TB) *Store {
	g := open(t)
	inbox(t, g, "h.json", sample()[:1])
	load(t, g, "hotels", "h.json", false)
	g.SetLifecycle(ctx, "a", []int64{1}, "published", "Owner confirmed, 17 Dec 2026")
	if err := g.DecideContact(ctx, "a", 1, true, "Called, manager answered", ""); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestClaimRules(t *testing.T) {
	g := claimable(t)
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	const secret = "s"
	a, err := g.StartClaim(ctx, secret, 1, "Ada Obi", "Owner", "1.1.1.1")
	if err != nil || a.Phone != "+2348031110001" {
		t.Fatal(a, err)
	}
	if _, err := g.StartClaim(ctx, secret, 1, "Ada Obi", "Owner", "1.1.1.1"); err == nil {
		t.Error("a second code within a minute must be refused")
	}
	var stored string
	g.DB.QueryRow(`SELECT code_hash||token_hash FROM claims`).Scan(&stored)
	if strings.Contains(stored, a.Code) && len(a.Code) == 6 && strings.Contains(stored, a.Token) {
		t.Error("the code or token is stored in the clear")
	}
	wrong := "000000"
	if a.Code == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		if g.Verify(ctx, secret, a.Token, wrong) == nil {
			t.Fatal("a wrong code was accepted")
		}
	}
	if g.Verify(ctx, secret, a.Token, a.Code) == nil {
		t.Error("after five wrong tries even the right code must fail")
	}
	now = now.Add(2 * time.Minute)
	b, err := g.StartClaim(ctx, secret, 1, "Ada Obi", "Owner", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	if g.Verify(ctx, secret, b.Token, b.Code) == nil {
		t.Error("a code must expire after ten minutes")
	}
	c, err := g.StartClaim(ctx, secret, 1, "Ada Obi", "Owner", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Verify(ctx, secret, c.Token, c.Code); err != nil {
		t.Fatal(err)
	}
	if g.Verify(ctx, secret, c.Token, c.Code) == nil {
		t.Error("a code must work once")
	}
	if m, _ := g.MyClaim(ctx, c.Token); m.Status != "pending" || count(t, g, `SELECT count(*) FROM hotels WHERE claim_state='approved'`) != 0 {
		t.Error("a right code makes a claim pending, never approved")
	}
	now = now.Add(2 * time.Minute)
	if _, err := g.StartClaim(ctx, secret, 1, "Ada Obi", "Owner", "1.1.1.1"); err == nil {
		t.Error("a fourth code in a day must be refused")
	}
	ok := Decision{Evidence: "CAC certificate seen", Callback: "Spoke to the manager"}
	if _, _, _, err := g.ApproveClaim(ctx, "boss", c.Claim, ok); err == nil {
		t.Error("approval needs a document")
	}
	if err := g.AddEvidence(ctx, c.Token, "../../x.pdf", []byte("<script>")); err == nil {
		t.Error("only PDF, JPG and PNG documents")
	}
	if err := g.AddEvidence(ctx, c.Token, "../../cac.pdf", []byte("%PDF-1.4 test")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := g.ApproveClaim(ctx, "boss", c.Claim, Decision{}); err == nil {
		t.Error("approval needs both notes")
	}
	if _, _, _, err := g.ApproveClaim(ctx, "boss", c.Claim, ok); err != nil {
		t.Fatal(err)
	}
	if err := g.Link(ctx, "boss", 1, 7, "+2348099999999"); err == nil {
		t.Error("another phone must not get the hotel")
	}
	if err := g.Link(ctx, "boss", 1, 7, "+2348031110001"); err != nil {
		t.Fatal(err)
	}
	if err := g.Link(ctx, "boss", 1, 8, "+2348031110001"); err == nil {
		t.Error("a hotel with an owner must not be given away")
	}
	if tenant, err := g.SuspendClaim(ctx, "boss", c.Claim, true, "Complaint received"); err != nil || tenant != 7 {
		t.Error("suspending must name the registered hotel", tenant, err)
	}
}

func TestTwoClaimsAtOnce(t *testing.T) {
	g := claimable(t)
	// Two people proved the same phone before anyone looked.
	for i := 1; i <= 2; i++ {
		g.DB.Exec(`INSERT INTO claims(hotel_id,phone,name,role,token_hash,status,ip,created_at) VALUES(1,'+2348031110001','N','R',?,'pending','x',?)`, fmt.Sprint(i), g.ts())
		g.DB.Exec(`INSERT INTO evidence(claim_id,file,name,mime,bytes,created_at) VALUES(?,?,'n','application/pdf',1,'x')`, i, fmt.Sprint(i))
	}
	g.DB.Exec(`UPDATE hotels SET claim_state='pending'`)
	ok := Decision{Evidence: "CAC certificate seen", Callback: "Spoke to the manager"}
	if _, _, _, err := g.ApproveClaim(ctx, "b", 1, ok); err == nil || !strings.Contains(err.Error(), "disputed") {
		t.Errorf("a disputed hotel must not be approved: %v", err)
	}
	if err := g.RejectClaim(ctx, "b", 2, "Not the owner"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wins := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, _, err := g.ApproveClaim(ctx, "b", 1, ok); wins <- err }()
	}
	wg.Wait()
	close(wins)
	won := 0
	for err := range wins {
		if err == nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d approvals went through at once, want 1", won)
	}
	if _, err := g.DB.Exec(`UPDATE claims SET status='approved' WHERE id=2`); err == nil {
		t.Error("the database itself must refuse a second owner")
	}
}

func TestInvitations(t *testing.T) {
	g := claimable(t)
	if _, err := g.DraftInvite(ctx, "a", "https://ghms.ng", "ghms.ng", 1, ""); err == nil {
		t.Error("an invitation needs a reason we may write")
	}
	text, err := g.DraftInvite(ctx, "a", "https://ghms.ng", "ghms.ng", 1, "Manager asked on a call")
	if err != nil || len(text) > 160 || !strings.Contains(text, "/claim/1") || !strings.Contains(text, "/stop/") {
		t.Fatalf("%q (%d) %v", text, len(text), err)
	}
	if _, err := g.DraftInvite(ctx, "a", "https://ghms.ng", "ghms.ng", 1, "Manager asked on a call"); err == nil {
		t.Error("one invitation for each number")
	}
	if _, _, err := g.TakeInvite(ctx, "a", 1, 0); err == nil {
		t.Error("the daily limit must hold")
	}
	code := text[strings.Index(text, "/stop/")+6:]
	if err := g.Stop(ctx, code); err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.TakeInvite(ctx, "a", 1, 10); err == nil {
		t.Error("nothing may be sent after a stop")
	}
	if _, err := g.DraftInvite(ctx, "a", "https://ghms.ng", "ghms.ng", 1, "Manager asked on a call"); err == nil {
		t.Error("a number that said stop must not be invited again")
	}
}

// many fills a guide with invented hotels over all 37 states.
func many(t testing.TB, n int) *Store {
	g := open(t)
	tx, _ := g.DB.Begin()
	st, err := tx.Prepare(`INSERT INTO hotels(source,source_id,name,name_key,state,city,address,address_ok,lifecycle,phone,lat_e6,lng_e6,pin_precision,source_hash,import_id,created_at,updated_at) VALUES('test',?,?,?,?,?,?,1,'published',?,?,?,'building','x',1,'x','x')`)
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"Palm", "River", "Royal", "Garden", "Crystal", "Unity", "Sunrise", "Harbour", "Cedar", "Golden"}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("%s %s Hotel %d", words[i%10], words[i/10%10], i)
		var lat, lng any
		if i%3 != 0 {
			lat, lng = 4_300_000+(i*7919)%9_500_000, 2_700_000+(i*104729)%11_900_000
		}
		if _, err := st.Exec(i, name, Key(name), States[i%37], fmt.Sprintf("Town %d", i%29), fmt.Sprintf("%d Sample Road", i), fmt.Sprintf("+23480%08d", i), lat, lng); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	g.DB.Exec(`ANALYZE`)
	return g
}

func TestPagesReachEveryHotelOnce(t *testing.T) {
	g := many(t, 2000)
	seen, f := map[int64]bool{}, Find{State: "Lagos", Limit: 20}
	var last Page
	for {
		p, err := g.List(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range p.Hotels {
			if seen[c.ID] || c.State != "Lagos" {
				t.Fatalf("hotel %d twice, or from %s", c.ID, c.State)
			}
			seen[c.ID] = true
		}
		last = p
		if p.Next == "" {
			break
		}
		f.After = p.Next
	}
	if want := count(t, g, `SELECT count(*) FROM hotels WHERE state='Lagos'`); len(seen) != want {
		t.Errorf("pages showed %d of %d", len(seen), want)
	}
	back, err := g.List(ctx, Find{State: "Lagos", Limit: 20, Before: last.Prev})
	if err != nil || len(back.Hotels) != 20 || back.Next == "" || back.Hotels[19].thin > last.Hotels[0].thin {
		t.Errorf("going back: %d %v", len(back.Hotels), err)
	}
	if _, err := g.List(ctx, Find{After: "nonsense"}); err == nil {
		t.Error("a broken page mark must be refused")
	}
}

func TestFullestFirstAndSearch(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []m{
		{"hotel_id": 1, "name": "Abacus Hotel", "state": "Lagos", "city": "Yaba", "address": "2 Herbert Macaulay Way, Yaba"},
		{"hotel_id": 2, "name": "Palmcourt Suites", "state": "Lagos", "city": "Ikeja", "address": "4 Crescent Road, Ikeja", "rooms": []m{{"name": "Standard"}, {"name": "Deluxe"}}},
		{"hotel_id": 3, "name": "Zenith Inn", "state": "Lagos", "city": "Lekki", "address": "9 Sample Street, Lekki"},
	})
	load(t, g, "hotels", "h.json", false)
	g.SetLifecycle(ctx, "a", []int64{1, 2, 3}, "published", "Owner confirmed, 17 Dec 2026")
	g.DB.Exec(`INSERT INTO images(hotel_id,sha256,original,width,height,bytes,import_id,created_at,status) VALUES(3,'abc','x',800,600,1,1,'x','approved')`)
	g.DB.Exec(`UPDATE hotels SET ` + setCover)
	names := func(q string) string {
		p, err := g.List(ctx, Find{Q: q})
		if err != nil {
			t.Fatal(q, err)
		}
		var out []string
		for _, c := range p.Hotels {
			out = append(out, c.Name)
		}
		return strings.Join(out, ", ")
	}
	if got := names(""); got != "Zenith Inn, Palmcourt Suites, Abacus Hotel" {
		t.Errorf("photo first, then rooms, then the rest; got %s", got)
	}
	for q, want := range map[string]string{"palm": "Palmcourt Suites", "hotels in lekki": "Zenith Inn", "cresc ikeja": "Palmcourt Suites", "court": "Palmcourt Suites", `"zen* OR (`: "", "ZÉNITH": "Zenith Inn", "nothing": ""} {
		if got := names(q); got != want {
			t.Errorf("search %q gave %q, want %q", q, got, want)
		}
	}
	// The index follows an edit.
	if err := g.Edit(ctx, "a", 1, Edit{Name: "Bluebird Lodge", State: "Lagos", City: "Yaba", Address: "2 Herbert Macaulay Way, Yaba"}); err != nil {
		t.Fatal(err)
	}
	if names("abacus") != "" || names("blueb") != "Bluebird Lodge" {
		t.Error("search doesn't follow an edit")
	}
	if b := g.Best(ctx); len(b) != 2 || b[0].Rooms+b[1].Rooms != "Standard · Deluxe" {
		t.Errorf("the home page should show the two with details: %v", b)
	}
}

func TestLargeGuideUsesItsIndexes(t *testing.T) {
	g := many(t, 15000)
	for q, index := range map[string]string{
		`SELECT id FROM hotels WHERE ` + live + ` AND state='Lagos' AND (thin,name_key,id)>(12,'m',1) ORDER BY thin,name_key,id LIMIT 21`:                                            "hotels_state",
		`SELECT id FROM hotels WHERE ` + live + ` AND lat_e6 IS NOT NULL AND pin_precision='building' AND lat_e6 BETWEEN 6000000 AND 6100000 AND lng_e6 BETWEEN 3000000 AND 4000000`: "hotels_pin",
		`SELECT state,count(*) FROM hotels INDEXED BY hotels_state WHERE ` + live + ` GROUP BY state`:                                                                                "hotels_state",
	} {
		rows, err := g.rows(ctx, `EXPLAIN QUERY PLAN `+q)
		if err != nil || !strings.Contains(fmt.Sprint(rows), index) || strings.Contains(fmt.Sprint(rows), "TEMP B-TREE") {
			t.Errorf("want %s without sorting: %v %v", index, rows, err)
		}
	}
	near, err := g.Near(ctx, 6.6, 3.35, 20)
	if err != nil || len(near) != 20 || !sort.SliceIsSorted(near, func(i, j int) bool { return near[i].Km < near[j].Km }) {
		t.Fatalf("near: %d %v", len(near), err)
	}
	// The same answer as measuring every hotel.
	best := 1e9
	rows, _ := g.rows(ctx, `SELECT lat_e6,lng_e6 FROM hotels WHERE lat_e6 IS NOT NULL`)
	for _, r := range rows {
		best = min(best, Km(6.6, 3.35, float64(r["lat_e6"].(int64))/1e6, float64(r["lng_e6"].(int64))/1e6))
	}
	if d := near[0].Km - best; d > .06 || d < -.06 {
		t.Errorf("closest is %v km, want %v", near[0].Km, best)
	}
	for z := 5; z <= 18; z++ {
		half := 8.0 / float64(int(1)<<(z-5))
		pins, err := g.Pins(ctx, 8-half, 9-half, 8+half, 9+half, z)
		if err != nil || len(pins) > 250 {
			t.Errorf("zoom %d: %d marks %v", z, len(pins), err)
		}
	}
}

func BenchmarkGuide(b *testing.B) {
	g := many(b, 15000)
	mid, _ := g.List(ctx, Find{State: "Lagos", Q: "", Limit: 20})
	for name, fn := range map[string]func() error{
		"state page":    func() error { _, e := g.List(ctx, Find{State: "Lagos", After: mid.Next}); return e },
		"search rare":   func() error { _, e := g.List(ctx, Find{Q: "crystal 1234"}); return e },
		"search common": func() error { _, e := g.List(ctx, Find{Q: "royal"}); return e },
		"search town":   func() error { _, e := g.List(ctx, Find{State: "Lagos", Q: "sample road"}); return e },
		"no match":      func() error { _, e := g.List(ctx, Find{Q: "zzzz"}); return e },
		"near":          func() error { _, e := g.Near(ctx, 6.6, 3.35, 20); return e },
		"map":           func() error { _, e := g.Pins(ctx, 2.6, 4.2, 14.7, 13.9, 6); return e },
		"count":         func() error { _, e := g.Count(ctx); return e },
	} {
		b.Run(name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if err := fn(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
