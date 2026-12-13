package edge

import "testing"

func TestUpdateTimesAreSpread(t *testing.T) {
	seen := map[string]bool{}
	for i := range 200 {
		at := spreadTime("hotel-token-" + string(rune('a'+i%26)) + string(rune('a'+i/26)))
		if at < "02:00" || at > "04:59" || len(at) != 5 {
			t.Fatal("outside the quiet hours:", at)
		}
		if spreadTime("hotel-token-"+string(rune('a'+i%26))+string(rune('a'+i/26))) != at {
			t.Fatal("time must be stable for a hotel")
		}
		seen[at] = true
	}
	if len(seen) < 100 {
		t.Fatalf("200 hotels share only %d minutes", len(seen))
	}
	if spreadTime("") != "03:30" {
		t.Fatal("unpaired PC keeps the default")
	}
}
