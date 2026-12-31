package cloud

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The server gives every answer a minute. A big file on weak internet needs
// longer, and gets it as long as something is still arriving (T240).
func TestSlowDownloadsAreNotCutOff(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 64<<10)
	for _, kept := range []bool{true, false} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if kept {
				w = patient(w)
			}
			for range 6 {
				w.Write(body)
				time.Sleep(60 * time.Millisecond)
			}
		}))
		srv.Config.WriteTimeout = 150 * time.Millisecond
		srv.Start()
		res, err := http.Get(srv.URL)
		n := 0
		if err == nil {
			b, _ := io.ReadAll(res.Body)
			res.Body.Close()
			n = len(b)
		}
		srv.Close()
		if (n == 6*len(body)) != kept {
			t.Errorf("patient=%v: %d of %d bytes", kept, n, 6*len(body))
		}
	}
}
