package cloud

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// BenchmarkGuestResponse measures the HTTP handler including SQLite reads,
// ranking, rendering and response headers. Only the temporary server sees data.
func BenchmarkGuestResponse(b *testing.B) {
	b.Setenv("HMS_DIRECTORY", "1")
	s, err := New(Config{DataDir: b.TempDir(), PublicURL: "https://ghms.ng", BaseDomain: "ghms.ng", Secret: strings.Repeat("x", 40)})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(s.Close)
	// A repeatable mixture of towns, name prefixes and facilities.
	_, err = s.guide.DB.Exec(`WITH RECURSIVE ids(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM ids WHERE i<8000)
 INSERT INTO hotels(id,source,source_id,name,name_key,state,city,lga,address,address_ok,amenities,source_hash,import_id,lifecycle,thin,created_at,updated_at,facilities,room_names)
 SELECT i,'test',i, title||i,lower(title)||i,region,town,'',i||' Garden Road',1,'[]','',0,'published',0,'x','x',i%16,'Standard'
 FROM (SELECT i, CASE i%7 WHEN 0 THEN 'Palm Hotel ' WHEN 1 THEN 'Garden Lodge ' ELSE 'Sunrise Suites ' END title,
 CASE i%4 WHEN 0 THEN 'Lagos' WHEN 1 THEN 'Enugu' WHEN 2 THEN 'Oyo' ELSE 'Abia' END region,
 CASE i%4 WHEN 0 THEN 'Ikeja' WHEN 1 THEN 'Enugu' WHEN 2 THEN 'Ibadan' ELSE 'Aba' END town FROM ids)`)
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct{ name, path, want string }{
		{"Home", "/", "8,000"},
		{"Browse", "/find", "/directory/hotel/"},
		{"Town", "/find?q=Ikeja", "/directory/hotel/"},
		{"Hotel", "/find?q=garden+lodge+197", "Garden Lodge 197"},
		{"Suggest", "/api/suggest?q=gar", "Garden Lodge"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s.suggestLimit = newRateLimiter(b.N+10, time.Minute)
			w := get(s, tc.path)
			if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) {
				b.Fatalf("unexpected %d result for %s, expected %q", w.Code, tc.path, tc.want)
			}
			samples := make([]int64, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if r := get(s, tc.path); r.Code != 200 {
					b.Fatal(r.Code)
				}
				samples[i] = time.Since(start).Nanoseconds()
			}
			b.StopTimer()
			slices.Sort(samples)
			for _, p := range []int{50, 95, 99} {
				b.ReportMetric(float64(samples[(p*b.N-1)/100])/1e3, fmt.Sprintf("p%d-us", p))
			}
		})
	}
}
