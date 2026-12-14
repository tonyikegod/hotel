package staffapi

// Benchmarks for the busy screens on the BIG test hotel (T61). They need a
// hotel made by tools/bighotel and skip without one:
//
//	go run -tags devsqlite ./tools/bighotel -out /dev/shm/big/hotel.db
//	HMS_BIG_HOTEL=/dev/shm/big/hotel.db go test -tags devsqlite -run '^$' -bench Big -benchtime 20x ./internal/staffapi/
//
// The hotel is copied first, so the benchmarks never change it.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"hms/internal/auth"
	"hms/internal/hotel"
)

func bigAPI(b *testing.B) (*API, string, *hotel.Hotel) {
	b.Helper()
	src := os.Getenv("HMS_BIG_HOTEL")
	if src == "" {
		b.Skip("set HMS_BIG_HOTEL to a hotel.db made by tools/bighotel")
	}
	dst := filepath.Join(b.TempDir(), "hotel.db")
	in, err := os.Open(src)
	if err != nil {
		b.Fatal(err)
	}
	out, _ := os.Create(dst)
	io.Copy(out, in)
	in.Close()
	out.Close()
	h, err := hotel.Open(dst)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { h.Close() })
	sig, _ := auth.NewSigner("benchmark-secret-benchmark-secret-0123")
	a := New(Options{Hotel: h, Signer: sig, GzipAnswers: true}) // as on the hotel PC
	r := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader([]byte(`{"username":"admin","password":"admin-password"}`)))
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	var tok struct{ Token string }
	json.Unmarshal(w.Body.Bytes(), &tok)
	if tok.Token == "" {
		b.Fatalf("login: %d %s", w.Code, w.Body)
	}
	return a, tok.Token, h
}

// BenchmarkBigScreens times the API calls each busy screen makes, as the
// screen makes them (gzip accepted), and reports the answer's size.
func BenchmarkBigScreens(b *testing.B) {
	a, tok, h := bigAPI(b)
	today := h.Today()
	month := today[:8] + "01"
	for _, s := range []struct{ name, path string }{
		{"RoomsBoard", "/api/v1/board"},
		{"Today", "/api/v1/today"},
		{"Calendar14", "/api/v1/calendar?from=" + today + "&days=14"},
		{"Calendar31", "/api/v1/calendar?from=" + month + "&days=31"},
		{"BookingsSearch", "/api/v1/bookings/search?q=Ada"},
		{"BookingsList", "/api/v1/bookings?from=" + month + "&to=" + today},
		{"Guests", "/api/v1/guests?q="},
		{"GuestsSearch", "/api/v1/guests?q=Obi"},
		{"ReportsMonth", "/api/v1/reports/summary?from=" + month + "&to=" + today},
		{"ActivityLog", "/api/v1/audit"},
		{"Stock", "/api/v1/stock"},
		{"Departments", "/api/v1/departments?from=" + today + "&to=" + today},
		{"Kitchen", "/api/v1/kitchen"},
		{"Shifts", "/api/v1/shifts"},
		{"Register", "/api/v1/register?from=" + month + "&to=" + today},
		{"Expenses", "/api/v1/expenses"},
		{"Invoices", "/api/v1/invoices"},
		{"Notifications", "/api/v1/notifications"},
	} {
		b.Run(s.name, func(b *testing.B) {
			var size int
			for i := 0; i < b.N; i++ {
				r := httptest.NewRequest("GET", s.path, nil)
				r.Header.Set("Authorization", "Bearer "+tok)
				r.Header.Set("Accept-Encoding", "gzip")
				w := httptest.NewRecorder()
				a.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					b.Fatalf("%s: %d %s", s.path, w.Code, w.Body)
				}
				size = w.Body.Len()
			}
			b.ReportMetric(float64(size)/1024, "KB")
		})
	}
}
