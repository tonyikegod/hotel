package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// listsGuide has 10 hotels in Lekki, 7 of them with a pool, 3 with a gym, and
// one in Epe whose town is only in its address.
func listsGuide(t *testing.T) *Server {
	s, _ := guideServer(t)
	ctx := context.Background()
	var list []map[string]any
	for i := 20; i < 30; i++ {
		has := []string{"Parking"}
		if i < 27 {
			has = append(has, "Pool", "Swimming Pool")
		}
		if i < 23 {
			has = append(has, "Gym")
		}
		list = append(list, map[string]any{"hotel_id": i, "name": fmt.Sprintf("Lekki Stay %d", i), "state": "Lagos", "city": "Lekki", "address": fmt.Sprintf("%d Example Street", i), "amenities": has})
	}
	list = append(list, map[string]any{"hotel_id": 40, "name": "luciano hotels and bar", "state": "Lagos", "address": "42 Umuebulu 2 Lekki"})
	b, _ := json.Marshal(list)
	os.WriteFile(filepath.Join(s.guide.Dir, "inbox", "l.json"), b, 0o644)
	s.guide.Queue(ctx, "hotels", "l.json", false, "test")
	if _, err := s.guide.WorkOne(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.guide.DB.Exec(`UPDATE hotels SET lifecycle='published' WHERE name LIKE 'Lekki Stay%' OR name LIKE 'luciano%'`); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFacilityListsAreOffered(t *testing.T) {
	s := listsGuide(t)
	b := get(s, "/directory/Lagos/Lekki?has=pool").Body.String()
	for _, want := range []string{"<title>Hotels with a swimming pool in Lekki, Lagos · ghms.ng</title>", "<h1>Hotels with a swimming pool in Lekki, Lagos</h1>",
		`rel="canonical" href="https://ghms.ng/directory/Lagos/Lekki?has=pool"`, "7 of the 10 hotels we list in Lekki, Lagos are said to have a swimming pool."} {
		if !strings.Contains(b, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	if strings.Contains(b, "noindex") {
		t.Error("a list with enough hotels should be offered")
	}
	// Too few, everything again, two facilities or a search: not offered.
	for _, p := range []string{"?has=gym", "?has=parking", "?has=pool%2Cparking", "?has=pool&q=stay"} {
		if !strings.Contains(get(s, "/directory/Lagos/Lekki"+p).Body.String(), "noindex") {
			t.Errorf("%s should be kept back", p)
		}
	}
	sm := get(s, "/sitemap-directory/0.xml").Body.String()
	if !strings.Contains(sm, "/directory/Lagos/Lekki?has=pool<") || strings.Contains(sm, "has=gym") || strings.Contains(sm, "Lekki?has=parking") {
		t.Error("the site map must offer the same lists as the pages")
	}
	// The place links to them, with true numbers, and answers from our records.
	b = get(s, "/directory/Lagos/Lekki").Body.String()
	for _, want := range []string{`href="/directory/Lagos/Lekki?has=pool">Swimming pool (7)</a>`, "Can I book a hotel in Lekki, Lagos here?", "(10): addresses"} {
		if !strings.Contains(b, want) {
			t.Errorf("the town's page lacks %q", want)
		}
	}
	if strings.Contains(b, "has=gym\"") {
		t.Error("a list that isn't offered shouldn't be linked")
	}
	if strings.Contains(get(s, "/directory/Lagos/Lekki?has=pool").Body.String(), "About hotels in") {
		t.Error("the answers belong on one page only")
	}
}

func TestListedHotelReadsWell(t *testing.T) {
	s := listsGuide(t)
	page := func(name string) string {
		var id int
		var key string
		s.guide.DB.QueryRow(`SELECT id,replace(name_key,' ','-') FROM hotels WHERE name=?`, name).Scan(&id, &key)
		return get(s, fmt.Sprintf("/directory/hotel/%d/%s", id, key)).Body.String()
	}
	b := page("Lekki Stay 20")
	if !strings.Contains(b, "Lekki Stay 20 is a hotel in Lekki, Lagos. Other listings say it has a swimming pool, parking and a gym.") {
		t.Error("the hotel's page doesn't describe it")
	}
	if !strings.Contains(b, "Other listings mention Swimming pool, Parking and Gym.") {
		t.Error("the description for search engines says too little")
	}
	if strings.Contains(b, "<li>Pool</li>") || strings.Count(b, "<li>Swimming Pool</li>") != 1 {
		t.Error("the pool is listed twice")
	}
	// No capitals, no town, nothing to describe.
	b = page("luciano hotels and bar")
	if !strings.Contains(b, "<h1>Luciano Hotels and Bar</h1>") || strings.Contains(b, "About Luciano") {
		t.Error("the name or the description is wrong")
	}
	if !strings.Contains(b, "More hotels in Lekki") {
		t.Error("its neighbours are those of the town its address ends with")
	}
}
