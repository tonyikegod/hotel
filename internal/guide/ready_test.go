package guide

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyReadyHotelsGoPublic(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{
		{"hotel_id": 1, "name": "Palm Court Hotel", "state": "Lagos12", "city": "Ikeja", "address": "12 Allen Avenue, Ikeja"},
		{"hotel_id": 2, "name": "Palm Court Suites", "state": "Lagos", "city": "Ikeja", "address": "14 Opebi Road, Ikeja", "amenities": []string{"Wifi"}, "rooms": []any{map[string]any{"name": "Deluxe"}}}, // fuller than 1: this one shows
		{"hotel_id": 3, "name": "Palm Court", "state": "Lagos", "city": "Lekki", "address": "3 Admiralty Way, Lekki"},                                                                                       // another town and street
		{"hotel_id": 4, "name": "No Street Inn", "state": "Kano", "city": "Kano", "address": "Kano"},
		{"hotel_id": 5, "name": "Where Lodge", "state": "Atlantis", "address": "1 Sea Road, Deep"},
		{"hotel_id": 6, "name": "Test Hotel", "state": "Edo", "address": "1 Ring Road, Benin"},
		{"hotel_id": 7, "name": "Joined Place Hotel", "state": "Abuja", "city": "Garki", "address": "1 Area Road, Garki"},
		{"hotel_id": 8, "name": "Put Away Inn", "state": "Edo", "city": "Benin", "address": "2 Ring Road, Benin"},
		{"hotel_id": 9, "name": "Numbered Inn", "state": "Edo", "city": "Auchi", "address": "9 Main Road, Auchi", "reported_room_count": 24},
	})
	load(t, g, "hotels", "h.json", false)
	if _, err := g.SetLifecycle(ctx, "rev", []int64{8}, "archived"); err != nil {
		t.Fatal(err)
	}
	joined := []Joined{{"Joined Place", "FCT"}}
	dry, err := g.PublishReady(ctx, "boss", joined, true)
	if err != nil || dry.Published != 3 || count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='published'`) != 0 {
		t.Fatalf("counting changed something: %+v %v", dry, err)
	}
	b, err := g.PublishReady(ctx, "boss", joined, false)
	if err != nil || b.Published != 3 || b.Waits[waitStreet] != 1 || b.Waits[waitState] != 1 || b.Waits[waitName] != 1 || b.Waits[waitTwin] != 1 || b.Waits[waitJoined] != 1 {
		t.Fatalf("%+v %v", b, err)
	}
	if count(t, g, `SELECT count(*) FROM hotels WHERE lifecycle='published' AND source_id IN ('2','3','9') AND locked=0`) != 3 {
		t.Error("the fullest of the doubles, the one in another town and the plain one should show, open to later imports")
	}
	if b, _ := g.PublishReady(ctx, "boss", joined, false); b.Published != 0 {
		t.Error("a second run found more")
	}
	if d, err := g.Get(ctx, 9); err != nil || d.Reported != 24 {
		t.Error("rooms reported", d.Reported, err)
	}
	// A person says the two are different hotels: then both show.
	g.DB.Exec(`UPDATE duplicates SET status='different'`)
	if b, _ := g.PublishReady(ctx, "boss", joined, false); b.Published != 1 || b.Waits[waitTwin] != 0 {
		t.Errorf("after a person decided: %+v", b)
	}
	var out bytes.Buffer
	if err := g.Counts(ctx, &out); err != nil || !strings.Contains(out.String(), "PUBLIC in the directory") || !strings.Contains(out.String(), waitStreet) {
		t.Error(out.String(), err)
	}
}

// A source page read half way must not empty a listing guests can see.
func TestAnImportNeverSwapsSomethingForNothing(t *testing.T) {
	g := open(t)
	full := map[string]any{"hotel_id": 1, "name": "Palm Court", "state": "Lagos", "city": "Ikeja", "lga": "Ikeja", "address": "12 Allen Avenue, Ikeja", "amenities": []string{"Wifi"}, "room_count": 12}
	inbox(t, g, "h.json", []map[string]any{full})
	load(t, g, "hotels", "h.json", false)
	g.PublishReady(ctx, "boss", nil, false)
	inbox(t, g, "h2.json", []map[string]any{{"hotel_id": 1, "name": "Palm Court Ikeja", "state": "", "address": "Ikeja"}})
	load(t, g, "hotels", "h2.json", false)
	if count(t, g, `SELECT count(*) FROM hotels WHERE name='Palm Court Ikeja' AND state='Lagos' AND city='Ikeja' AND lga='Ikeja' AND address='12 Allen Avenue, Ikeja' AND address_ok=1 AND amenities!='[]' AND reported_rooms=12 AND lifecycle='published'`) != 1 {
		t.Error("the new name should come in, and the rest stay")
	}
}

func TestPhotoFolder(t *testing.T) {
	g := open(t)
	inbox(t, g, "h.json", []map[string]any{{"hotel_id": 7, "name": "Palm Court", "state": "Lagos"}})
	load(t, g, "hotels", "h.json", false)
	inbox(t, g, "p/7/a.jpg", photo(t, 640, 480))
	inbox(t, g, "p/7/.b.jpg.Xy1", []byte("half"))
	inbox(t, g, "p/7/c.webp", []byte("x"))
	inbox(t, g, "p/7/notes.json", []byte(`{"images":[{"local_path":"out/images/7/a.jpg","room_name":"Deluxe"}]}`))
	inbox(t, g, "p/404/a.jpg", photo(t, 650, 480)) // no such hotel
	os.Symlink("/etc/passwd", filepath.Join(g.Dir, "inbox", "p/7/z.jpg"))
	f, err := g.PhotoFolder("p", "photos.jsonl")
	if err != nil || f != (Folder{Hotels: 2, Photos: 2, Unusable: 1, Unfinished: 1}) && f != (Folder{Hotels: 2, Photos: 2, Unusable: 2}) {
		t.Fatalf("%+v %v", f, err)
	}
	n, _ := load(t, g, "images", "photos.jsonl", false)
	if n[0] != 1 || n[3] != 1 || count(t, g, `SELECT count(*) FROM images WHERE hotel_id=1 AND room='Deluxe' AND status='staged'`) != 1 {
		t.Errorf("only its own hotel's photo, waiting for a person: %v", n)
	}
	if _, err := g.PhotoFolder("../..", "x.jsonl"); err == nil {
		t.Error("left the inbox")
	}
}
