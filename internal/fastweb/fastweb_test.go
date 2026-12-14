package fastweb

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, path string, hdr ...string) *http.Response {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Result()
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	var rd io.Reader = res.Body
	if res.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(res.Body)
		if err != nil {
			t.Fatalf("not gzip: %v", err)
		}
		rd = zr
	}
	b, _ := io.ReadAll(rd)
	return string(b)
}

var big = strings.Repeat("let x = 1; // the staff app\n", 200)

func testFiles() *Files {
	return NewFiles(fstest.MapFS{
		"app.js":          {Data: []byte(big)},
		"tiny.css":        {Data: []byte("a{}")},
		"logo.png":        {Data: append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 4000)...)},
		"index.html":      {Data: []byte("<!doctype html>" + big)},
		"help/index.html": {Data: []byte("<h1>Handbook</h1>")},
	})
}

func TestFilesCompressOnlyWhenAsked(t *testing.T) {
	fl := testFiles()
	res := get(t, fl, "/app.js", "Accept-Encoding", "gzip, deflate, br")
	if res.Header.Get("Content-Encoding") != "gzip" || body(t, res) != big {
		t.Fatalf("gzip asked: encoding %q", res.Header.Get("Content-Encoding"))
	}
	if !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatal("no Vary: Accept-Encoding")
	}
	if n := res.ContentLength; n <= 0 || n > int64(len(big)/4) {
		t.Fatalf("gzip copy is %d bytes for %d", n, len(big))
	}
	for _, ae := range []string{"", "identity", "gzip;q=0", "br"} {
		res = get(t, fl, "/app.js", "Accept-Encoding", ae)
		if res.Header.Get("Content-Encoding") != "" || body(t, res) != big {
			t.Fatalf("Accept-Encoding %q: got %q", ae, res.Header.Get("Content-Encoding"))
		}
	}
	// small files and pictures are never compressed
	if res = get(t, fl, "/tiny.css", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "" {
		t.Fatal("compressed a 3-byte file")
	}
	if res = get(t, fl, "/logo.png", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "" {
		t.Fatal("compressed a picture")
	}
}

func TestFilesETagAnd304(t *testing.T) {
	fl := testFiles()
	res := get(t, fl, "/app.js")
	tag := res.Header.Get("ETag")
	if tag == "" || res.StatusCode != 200 {
		t.Fatalf("first fetch: %d, ETag %q", res.StatusCode, tag)
	}
	res = get(t, fl, "/app.js", "If-None-Match", tag)
	if res.StatusCode != http.StatusNotModified || body(t, res) != "" {
		t.Fatalf("unchanged file: %d", res.StatusCode)
	}
	// the gzip copy has its own fingerprint, and either one means "I have it"
	gz := get(t, fl, "/app.js", "Accept-Encoding", "gzip").Header.Get("ETag")
	if gz == tag {
		t.Fatal("the gzip copy has the same strong ETag as the plain file")
	}
	for _, have := range []string{gz, "W/" + tag, `"other", ` + tag, "*"} {
		if res = get(t, fl, "/app.js", "If-None-Match", have, "Accept-Encoding", "gzip"); res.StatusCode != http.StatusNotModified {
			t.Fatalf("If-None-Match %s: %d", have, res.StatusCode)
		}
	}
	if res = get(t, fl, "/app.js", "If-None-Match", `"something-else"`); res.StatusCode != 200 {
		t.Fatalf("changed file: %d", res.StatusCode)
	}
	// a folder serves its index.html, like http.FileServer
	if res = get(t, fl, "/help/"); res.StatusCode != 200 || body(t, res) != "<h1>Handbook</h1>" {
		t.Fatalf("/help/: %d", res.StatusCode)
	}
	if res = get(t, fl, "/help"); res.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("/help: %d", res.StatusCode)
	}
	if res = get(t, fl, "/missing.js"); res.StatusCode != 404 {
		t.Fatalf("missing file: %d", res.StatusCode)
	}
}

func TestVersionedLinksAreKeptAYear(t *testing.T) {
	fl := testFiles()
	f := fl.Get("app.js")
	fl.CacheControl = func(name string, r *http.Request) string {
		if Versioned(r, fl.Get(name)) {
			return Immutable
		}
		return "no-cache"
	}
	if cc := get(t, fl, "/app.js?v="+f.Short).Header.Get("Cache-Control"); cc != Immutable {
		t.Fatalf("current version: %q", cc)
	}
	if cc := get(t, fl, "/app.js?v=old").Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("an old link must not be kept a year: %q", cc)
	}
}

func json(n int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write([]byte(`{"rooms":"` + strings.Repeat("101 ", n) + `"}`))
	})
}

func TestCompressAnswers(t *testing.T) {
	h := Compress(json(2000))
	res := get(t, h, "/api/v1/board", "Accept-Encoding", "gzip")
	if res.Header.Get("Content-Encoding") != "gzip" || !strings.HasPrefix(body(t, res), `{"rooms":"101 101`) {
		t.Fatalf("big answer, gzip asked: %q", res.Header.Get("Content-Encoding"))
	}
	if res.Header.Get("ETag") != "" {
		t.Fatal("a no-store answer got a fingerprint")
	}
	if res = get(t, h, "/api/v1/board"); res.Header.Get("Content-Encoding") != "" || !strings.HasPrefix(body(t, res), `{"rooms"`) {
		t.Fatal("compressed for a client that didn't ask")
	}
	// small answers stay as they are
	if res = get(t, Compress(json(3)), "/api/v1/status", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "" {
		t.Fatal("compressed a tiny answer")
	}
	// errors and redirects pass through
	h = Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(403)
		w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	if res = get(t, h, "/", "Accept-Encoding", "gzip"); res.StatusCode != 403 || res.Header.Get("Content-Encoding") != "" {
		t.Fatalf("error answer: %d %q", res.StatusCode, res.Header.Get("Content-Encoding"))
	}
}

func TestNeverCompressTwice(t *testing.T) {
	// a file's own gzip copy through the answer compressor (the staff app on the VPS)
	h := Compress(Compress(testFiles()))
	res := get(t, h, "/app.js", "Accept-Encoding", "gzip")
	if body(t, res) != big {
		t.Fatal("compressed twice: the body doesn't come back as the file")
	}
	// an answer gzipped by its handler, like a zip download
	h = Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(Gzip([]byte(big)))
	}))
	if body(t, get(t, h, "/", "Accept-Encoding", "gzip")) != big {
		t.Fatal("compressed an answer that was already compressed")
	}
	// and a JSON answer through two compressors
	if body(t, get(t, Compress(Compress(json(2000))), "/", "Accept-Encoding", "gzip"))[:9] != `{"rooms":` {
		t.Fatal("JSON compressed twice")
	}
}

func TestRepeatedCheckCostsA304(t *testing.T) {
	n := 0
	h := Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Write([]byte(`{"online":true,"unread":` + strings.Repeat(" ", n) + `3}`))
	}))
	res := get(t, h, "/api/v1/status")
	tag := res.Header.Get("ETag")
	if tag == "" {
		t.Fatal("a no-cache answer has no fingerprint")
	}
	if res = get(t, h, "/api/v1/status", "If-None-Match", tag); res.StatusCode != http.StatusNotModified || body(t, res) != "" {
		t.Fatalf("nothing changed: %d", res.StatusCode)
	}
	n = 1 // something changed
	if res = get(t, h, "/api/v1/status", "If-None-Match", tag); res.StatusCode != 200 {
		t.Fatalf("changed: %d", res.StatusCode)
	}
}

func TestFlushingAnswersAreNotHeldBack(t *testing.T) {
	srv := httptest.NewServer(Compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: one\n\n"))
		w.(http.Flusher).Flush()
		w.Write([]byte("data: two\n\n"))
	})))
	defer srv.Close()
	res, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	if string(b) != "data: one\n\ndata: two\n\n" || res.Header.Get("Content-Encoding") != "" {
		t.Fatalf("stream: %q %q", b, res.Header.Get("Content-Encoding"))
	}
}

// On the VPS, Caddy compresses: Fingerprint gives 304s but never gzips.
func TestFingerprintOnlyNeverCompresses(t *testing.T) {
	h := Fingerprint(json(2000))
	if res := get(t, h, "/", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "" || res.Header.Get("ETag") != "" {
		t.Fatalf("no-store answer: encoding %q, ETag %q", res.Header.Get("Content-Encoding"), res.Header.Get("ETag"))
	}
	h = Fingerprint(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Write([]byte(strings.Repeat("x", 5000)))
	}))
	res := get(t, h, "/", "Accept-Encoding", "gzip")
	tag := res.Header.Get("ETag")
	if res.Header.Get("Content-Encoding") != "" || tag == "" || len(body(t, res)) != 5000 {
		t.Fatalf("no-cache answer: encoding %q, ETag %q", res.Header.Get("Content-Encoding"), tag)
	}
	if res = get(t, h, "/", "If-None-Match", tag); res.StatusCode != http.StatusNotModified {
		t.Fatalf("unchanged: %d", res.StatusCode)
	}
	// files still come pre-compressed (made once, so it costs nothing per request)
	if res = get(t, Fingerprint(testFiles()), "/app.js", "Accept-Encoding", "gzip"); res.Header.Get("Content-Encoding") != "gzip" || body(t, res) != big {
		t.Fatal("file not served from its gzip copy")
	}
}
