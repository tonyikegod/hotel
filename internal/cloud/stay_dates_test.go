package cloud

import (
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// The search bar's test began to fail on 1 January 2027, because it had been
// written in 2026. Every case here has its own clock, at the moments where
// dates go wrong: the turn of a year, a month and a day in Lagos (one hour
// ahead of UTC), 29 February, and a page left open since yesterday (T243).
func TestStayDatesAtTheEdges(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.Parse("2006-01-02 15:04:05", s)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, x := range []struct {
		name, utc, in, out string
		ok                 bool
		line               string
	}{
		{"New Year's Eve", "2026-12-31 12:00:00", "2026-12-31", "2027-01-01", true, "31 Dec – 1 Jan 2027"},
		{"a second before midnight in Lagos", "2026-12-31 22:59:59", "2026-12-31", "2027-01-02", true, "31 Dec – 2 Jan 2027"},
		{"midnight in Lagos, still last year in London", "2026-12-31 23:00:00", "2027-01-01", "2027-01-02", true, "1 Jan – 2 Jan"},
		{"a page left open over New Year", "2026-12-31 23:00:00", "2026-12-31", "2027-01-02", false, "31 Dec 2026 – 2 Jan"},
		{"both days next year", "2026-06-01 08:00:00", "2027-01-30", "2027-02-02", true, "30 Jan 2027 – 2 Feb 2027"},
		{"the end of a month", "2027-04-30 22:30:00", "2027-04-30", "2027-05-01", true, "30 Apr – 1 May"},
		{"half an hour later it is May", "2027-04-30 23:00:00", "2027-04-30", "2027-05-01", false, "30 Apr – 1 May"},
		{"over a leap day", "2028-02-28 10:00:00", "2028-02-28", "2028-03-01", true, "28 Feb – 1 Mar"},
		{"on the leap day", "2028-02-28 23:00:00", "2028-02-29", "2028-03-01", true, "29 Feb – 1 Mar"},
		{"no such day", "2027-02-01 10:00:00", "2027-02-28", "2027-02-29", false, "Any dates"},
		{"a century without one", "2099-12-01 10:00:00", "2100-02-28", "2100-02-29", false, "Any dates"},
		{"a whole year, with a leap day in it", "2028-01-01 10:00:00", "2028-01-01", "2028-12-31", true, "1 Jan – 31 Dec"},
		{"a day more than a year", "2028-01-01 10:00:00", "2028-01-01", "2029-01-01", false, "1 Jan – 1 Jan 2029"},
		{"the same day", "2027-01-01 10:00:00", "2027-01-05", "2027-01-05", false, "5 Jan – 5 Jan"},
		{"the wrong way round", "2027-01-01 10:00:00", "2027-01-02", "2026-12-31", false, "2 Jan – 31 Dec 2026"},
	} {
		now := at(x.utc)
		s := &Server{cfg: Config{Now: func() time.Time { return now }}}
		q := url.Values{"check_in": {x.in}, "check_out": {x.out}}
		if w, ok := s.stayWanted(q); ok != x.ok || ok && (w.CheckIn != x.in || w.CheckOut != x.out) {
			t.Errorf("%s: searched %v %+v", x.name, ok, w)
		}
		if got := stayLine(q, s.now()); got != x.line+" · 1 adult, 1 room" {
			t.Errorf("%s: the bar says %q, want %q", x.name, got, x.line)
		}
	}

	// The same edges in words.
	for _, x := range []struct{ utc, words, in, out string }{
		{"2026-12-31 22:59:59", "Aba tonight", "2026-12-31", "2027-01-01"},
		{"2026-12-31 23:00:00", "Aba tonight", "2027-01-01", "2027-01-02"},
		{"2026-12-31 12:00:00", "Aba tomorrow for 2 nights", "2027-01-01", "2027-01-03"},
		{"2026-12-29 12:00:00", "Aba this weekend", "2027-01-01", "2027-01-03"},
		{"2028-02-28 12:00:00", "Aba tomorrow", "2028-02-29", "2028-03-01"},
		{"2028-02-29 12:00:00", "Aba tomorrow", "2028-03-01", "2028-03-02"},
		{"2027-02-28 12:00:00", "Aba tomorrow", "2027-03-01", "2027-03-02"},
	} {
		got := guide.ReadTrip(x.words, at(x.utc).In(lagos()), nil)
		if got.In != x.in || got.Out != x.out {
			t.Errorf("%s UTC, %q: %s to %s, want %s to %s", x.utc, x.words, got.In, got.Out, x.in, x.out)
		}
	}

	// A hotel's own page mends old dates instead of offering a day gone by.
	h, err := hotel.Open(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, x := range []struct{ utc, in, out, wantIn, wantOut string }{
		{"2026-12-31 22:59:59", "", "", "2026-12-31", "2027-01-01"},
		{"2026-12-31 23:00:00", "", "", "2027-01-01", "2027-01-02"},
		{"2026-12-31 23:00:00", "2026-12-31", "2027-01-03", "2027-01-01", "2027-01-03"},
		{"2026-12-31 23:00:00", "2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02"},
		{"2028-02-28 23:00:00", "2028-02-28", "2028-02-29", "2028-02-29", "2028-03-01"},
	} {
		h.Now = func() time.Time { return at(x.utc) }
		if in, out := nextStay(h, x.in, x.out); in != x.wantIn || out != x.wantOut {
			t.Errorf("%s UTC, a link for %s to %s: %s to %s, want %s to %s", x.utc, x.in, x.out, in, out, x.wantIn, x.wantOut)
		}
	}
}
