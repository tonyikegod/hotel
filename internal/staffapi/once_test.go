package staffapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hms/internal/hotel"
)

func press(a *API, staff int64, path, id string, next handler) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, nil)
	r.Header.Set("X-Request-Id", id)
	w := httptest.NewRecorder()
	a.once(w, r, hotel.Staff{ID: staff}, next)
	return w
}

func TestPressedTwiceSavedOnce(t *testing.T) {
	var a API
	var saved atomic.Int64
	slow := func(w http.ResponseWriter, _ *http.Request, _ hotel.Staff) {
		time.Sleep(20 * time.Millisecond)
		writeJSON(w, http.StatusOK, map[string]int64{"n": saved.Add(1)})
	}
	var wg sync.WaitGroup
	for range 10 { // all at the same moment
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := press(&a, 1, "/stock/1/move", "abc", slow); w.Code != 200 || w.Body.String() != "{\"n\":1}\n" {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	press(&a, 1, "/stock/1/move", "abc", slow) // and again later
	if saved.Load() != 1 {
		t.Fatalf("saved %d times", saved.Load())
	}
	// Another number, person or address is another change.
	press(&a, 1, "/stock/1/move", "abd", slow)
	press(&a, 2, "/stock/1/move", "abc", slow)
	press(&a, 1, "/stock/2/move", "abc", slow)
	press(&a, 1, "/stock/1/move", "", slow) // an older app sends no number
	if saved.Load() != 5 {
		t.Fatalf("saved %d, want 5", saved.Load())
	}
}

// A refusal is repeated as it was; a failure of ours, or a crash, is not
// remembered, so trying again can work.
func TestOnlyFailuresCanBeTriedAgain(t *testing.T) {
	var a API
	n := 0
	answer := func(status int) handler {
		return func(w http.ResponseWriter, _ *http.Request, _ hotel.Staff) {
			n++
			writeJSON(w, status, map[string]int{"n": n})
		}
	}
	press(&a, 1, "/x", "1", answer(409))
	if w := press(&a, 1, "/x", "1", answer(200)); w.Code != 409 || n != 1 {
		t.Fatalf("a refusal: %d after %d tries", w.Code, n)
	}
	press(&a, 1, "/x", "2", answer(500))
	if w := press(&a, 1, "/x", "2", answer(200)); w.Code != 200 {
		t.Fatalf("after a failure: %d", w.Code)
	}
	func() {
		defer func() { recover() }()
		press(&a, 1, "/x", "3", func(http.ResponseWriter, *http.Request, hotel.Staff) { panic("bug") })
	}()
	if w := press(&a, 1, "/x", "3", answer(200)); w.Code != 200 {
		t.Fatalf("after a crash: %d", w.Code)
	}
}

func TestKeptAnswersStayFew(t *testing.T) {
	var l onceList
	now := time.Now()
	for i := range 3 * onceMost {
		k := onceKey{1, "/x", fmt.Sprint(i)}
		e, mine := l.first(k, now.Add(time.Duration(i)*time.Millisecond))
		if !mine {
			t.Fatal("a new number was not new")
		}
		l.finish(k, e, 200, []byte("{}"))
	}
	if len(l.all) > onceMost {
		t.Fatalf("%d answers kept", len(l.all))
	}
	if _, mine := l.first(onceKey{1, "/x", fmt.Sprint(3*onceMost - 1)}, now); mine {
		t.Error("the newest answer was dropped")
	}
	l.first(onceKey{1, "/x", "late"}, now.Add(2*onceFor))
	if len(l.all) != 1 {
		t.Errorf("%d kept after they expired", len(l.all))
	}
}
