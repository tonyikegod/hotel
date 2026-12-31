package staffapi

import (
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"hms/internal/hotel"
)

// Every refusal the hotel core has a code for reaches the person in its own
// words. One this package doesn't know would be hidden as "something went
// wrong", like a fault of the program (found in a browser, T223).
func TestEveryRefusalIsShown(t *testing.T) {
	files, _ := filepath.Glob("../hotel/*.go")
	code := regexp.MustCompile(`&Error\{(?:Code: )?"([a-z_]+)"`)
	found := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range code.FindAllStringSubmatch(string(b), -1) {
			found[m[1]] = true
		}
	}
	if len(found) < 20 {
		t.Fatalf("only %d codes found", len(found))
	}
	delete(found, "locked") // only signing in says this, and answers it itself
	a := &API{o: Options{Log: slog.New(slog.DiscardHandler)}}
	for c := range found {
		w := httptest.NewRecorder()
		a.fail(w, &hotel.Error{Code: c, Msg: "why"})
		if w.Code >= 500 && c != "offline" {
			t.Errorf("%s is shown as a fault of the program", c)
		}
	}
}
