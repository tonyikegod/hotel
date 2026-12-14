package websec

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The locked sign-in message is shown on the staff screen as it is: it
// says "1 minute" or "15 minutes", never "minute(s)" (T62).
func TestTooManyReadsPlainly(t *testing.T) {
	for wait, want := range map[time.Duration]string{20 * time.Second: "Try again in 1 minute.", 15 * time.Minute: "Try again in 15 minutes."} {
		w := httptest.NewRecorder()
		TooMany(w, wait)
		if body := w.Body.String(); !strings.Contains(body, want) || strings.Contains(body, "(s)") {
			t.Errorf("wait %v: %s, want %q", wait, body, want)
		}
	}
}
