package staffapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// What staff read when something breaks says what to do next, never what broke.
func TestFailuresSayWhatToDo(t *testing.T) {
	a := &API{o: Options{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	for _, x := range []struct {
		err    error
		status int
		says   string
	}{
		{errors.New("sqlite: database is locked (code 5)"), http.StatusServiceUnavailable, "press the button again"},
		{errors.New("no such column: secret"), http.StatusInternalServerError, "Please try again"},
	} {
		w := httptest.NewRecorder()
		a.fail(w, x.err)
		if w.Code != x.status || !strings.Contains(w.Body.String(), x.says) || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "locked") {
			t.Errorf("%v: %d %s", x.err, w.Code, w.Body)
		}
	}
}
