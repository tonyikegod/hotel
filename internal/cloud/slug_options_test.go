package cloud

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

// T119: a hotel can pick a shorter address than its whole name, and only
// free ones are offered.
func TestAddressOptions(t *testing.T) {
	s := landingServer(t, 0)
	ctx := context.Background()
	if _, err := s.control.db.Exec(`INSERT INTO tenants(name,slug,phone,city,mode,created_at) VALUES('Danny White','dannywhite','08030000000','Abuja','cloud','x')`); err != nil {
		t.Fatal(err)
	}
	got := s.slugOptions(ctx, "Danny White Hotel", "Abuja", 6)
	for _, want := range []string{"dannywhitehotel", "danwhite", "danny-white", "dwhotel"} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is not offered: %v", want, got)
		}
	}
	if slices.Contains(got, "dannywhite") || len(got) > 6 {
		t.Fatalf("a taken address is offered, or too many: %v", got)
	}
	for _, o := range got {
		if !s.available(ctx, o) {
			t.Errorf("%q can't be used", o)
		}
	}
	// One word: a shorter form with "hotel".
	if got := s.slugOptions(ctx, "Ọ̀ṣun Palace", "", 6); !slices.Contains(got, "osunpalace") || !slices.Contains(got, "osun-palace") {
		t.Errorf("accents: %v", got)
	}
	if got := s.slugOptions(ctx, "Transcorp", "", 6); !slices.Contains(got, "transcorphotel") || !slices.Contains(got, "trahotel") {
		t.Errorf("one word: %v", got)
	}
	if got := s.slugOptions(ctx, "  ", "", 6); len(got) != 0 {
		t.Errorf("no name, no options: %v", got)
	}
	// The page asks for them as the name is typed.
	w := get(s, "/signup/suggest?name=Danny%20White%20Hotel&city=Abuja")
	var r struct {
		Slug    string   `json:"slug"`
		Options []string `json:"options"`
	}
	if json.Unmarshal(w.Body.Bytes(), &r); r.Slug != "dannywhitehotel" || len(r.Options) < 4 || slices.Contains(r.Options, "dannywhite") {
		t.Fatalf("%s", w.Body)
	}
}
