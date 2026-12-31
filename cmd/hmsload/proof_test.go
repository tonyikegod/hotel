package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestLoadSafety(t *testing.T) {
	for _, raw := range []string{"https://ghms.ng", "http://test.example:8090", "http://user@127.0.0.1:8090", "http://127.0.0.1:8090/elsewhere", "http://127.0.0.1:8090?secret=x", "http://0.0.0.0:8090", "file:///tmp"} {
		if localOrigin(raw) {
			t.Fatal("unsafe target accepted")
		}
	}
	if !localOrigin("http://127.0.0.1:8090") || !localOrigin("http://[::1]:8090") {
		t.Fatal("loopback refused")
	}
	r, _ := http.NewRequest("GET", "https://example.org", nil)
	if sameOrigin(r, nil) == nil {
		t.Fatal("redirect allowed")
	}
	if _, err := (fromAddress{}).RoundTrip(r); err == nil {
		t.Fatal("saved edge pairing escaped")
	}
}

func TestLoadEvidence(t *testing.T) {
	page := `<b>✓ Book online</b><section id="rooms">`
	if readyPage(500, page) || readyPage(200, "error") || readyPage(200, page+"Booking is paused") || !readyPage(200, page) {
		t.Fatal("bad online classification")
	}
	st := newStats()
	for i := range sampleLimit + 17 {
		st.record("page", time.Duration(i), 200, nil)
	}
	v := st.times["page"]
	if v.n != sampleLimit+17 || len(v.samples) != sampleLimit || v.slowest != sampleLimit+16 {
		t.Fatal("inconsistent reservoir")
	}
	st.record("booking: no room free", 0, 409, nil)
	if st.failed() {
		t.Fatal("normal conflict")
	}
	st.record("page", 0, 404, nil)
	st.record("page", 0, 0, errors.New("private token"))
	st.record("booking: failed", 0, 200, nil)
	if !st.failed() || len(st.errs) != 3 {
		t.Fatal(st.errs)
	}
	for k := range st.errs {
		if strings.Contains(k, "private") {
			t.Fatal("leaked transport detail")
		}
	}
}
