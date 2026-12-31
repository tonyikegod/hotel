package cloud

import (
	"context"
	"strings"
	"testing"
)

// The page of a record put away as a double leads to the one that stayed, for
// now and not for good; once taken back it has its own page again (T196).
func TestDoubleLeadsToTheOneKept(t *testing.T) {
	s, _ := guideServer(t)
	ctx := context.Background()
	for _, q := range []string{`UPDATE hotels SET lifecycle='published',address=id||' Example Close, Ikeja' WHERE id IN (1,2)`, `DELETE FROM duplicates`,
		`INSERT INTO duplicates(id,a,b,reason,created_at) VALUES(7,1,2,'test','x')`} {
		if _, err := s.guide.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.guide.DecideDuplicate(ctx, "a", 7, true, 1); err != nil {
		t.Fatal(err)
	}
	w := get(s, "/directory/hotel/2/hill-view-inn")
	if w.Code != 302 || w.Header().Get("Location") != "/directory/hotel/1/-" {
		t.Fatal(w.Code, w.Header())
	}
	if w = get(s, w.Header().Get("Location")); w.Code != 301 || !strings.HasPrefix(w.Header().Get("Location"), "/directory/hotel/1/palm") {
		t.Fatal(w.Code, w.Header())
	}
	if w = get(s, "/directory/hotel/3/secret-draft-lodge"); w.Code != 404 || strings.Contains(w.Body.String(), "Secret") {
		t.Error("a draft is still nobody's business", w.Code)
	}
	if err := s.guide.UndoDuplicate(ctx, "a", 7, "Two owners, two streets"); err != nil {
		t.Fatal(err)
	}
	if w = get(s, "/directory/hotel/2/hill-view-inn"); w.Code == 302 {
		t.Error("it is a hotel of its own again", w.Code)
	}
}
